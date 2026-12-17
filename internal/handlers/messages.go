package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/shridarpatil/whatomate/internal/templateutil"
	"github.com/shridarpatil/whatomate/internal/utils"
	"github.com/shridarpatil/whatomate/internal/websocket"
	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm/clause"
)

// ============================================================================
// Unified Message Sending
// ============================================================================

// OutgoingMessageRequest contains all parameters for sending any type of message
type OutgoingMessageRequest struct {
	// Required
	Account *models.WhatsAppAccount
	Contact *models.Contact

	// Message type determines which fields are used
	Type models.MessageType // text, image, video, audio, document, interactive, template

	// Text messages
	Content string

	// Media messages (image, video, audio, document)
	MediaID       string // WhatsApp media ID (if already uploaded)
	MediaData     []byte // Raw media data (if upload needed)
	MediaURL      string // Local media URL (for storage)
	MediaMimeType string
	MediaFilename string
	Caption       string

	// Interactive messages
	InteractiveType string            // "button", "list", "cta_url", "voice_call"
	BodyText        string            // Body text for interactive messages
	Buttons         []whatsapp.Button // For button/list messages
	ButtonText      string            // For CTA URL button
	URL             string            // For CTA URL button

	// voice_call interactive (WhatsApp Business Calling)
	DisplayText      string // Button face label
	TTLMinutes       int    // How long the button stays clickable; 0 ⇒ Meta default
	VoiceCallPayload string // Opaque round-trip string; server-set, e.g. "agent:<uuid>" for sticky routing

	// Template messages
	Template            *models.Template
	BodyParams          map[string]string // Parameter name -> value (supports both named and positional)
	HeaderParams        map[string]string // Header-only param values; falls back to BodyParams if empty (used for TEXT headers with a {{var}})
	HeaderMediaID       string            // WhatsApp media ID for template header (IMAGE/VIDEO/DOCUMENT)
	HeaderMediaFilename string            // Filename — required by Meta for DOCUMENT headers
	ButtonURLParams     map[string]string // Button index (as string) -> dynamic URL param value

	// WhatsApp Flow messages
	FlowID          string // Meta Flow ID
	FlowHeader      string // Optional header text for flow
	FlowCTA         string // CTA button text (max 20 chars)
	FlowToken       string // Unique token for flow response tracking
	FlowFirstScreen string // First screen name to navigate to

	// Reply context
	ReplyToMessage *models.Message
}

// MessageSendOptions configures optional behaviors for message sending
type MessageSendOptions struct {
	// BroadcastWebSocket enables WebSocket broadcast to org (default: true)
	BroadcastWebSocket bool

	// DispatchWebhook enables webhook dispatch for message.sent event (default: true)
	DispatchWebhook bool

	// TrackSLA enables SLA tracking for chatbot messages (default: false)
	TrackSLA bool

	// SentByUserID sets the user who sent the message (for agent messages)
	SentByUserID *uuid.UUID

	// SentByLabel names the sender on API sends, where SentByUserID is only the
	// API key's owner.
	SentByLabel string

	// ExistingMessage sends a message already saved, such as a held one, instead
	// of creating a new row.
	ExistingMessage *models.Message

	// Metadata is added to the new message's metadata.
	Metadata models.JSONB

	// Async if true, sends in background goroutine and returns immediately
	// Message is persisted before send, status updated after
	Async bool

	// MarkIncomingRead marks the contact's incoming messages as read after a
	// successful send. Used for chatbot replies so a bot-handled exchange
	// doesn't leave an "unread" badge in the agent's contact list.
	MarkIncomingRead bool
}

// setSender records who is sending. A person is named from their login. An API
// key can say who to show, because the key's owner usually didn't send it; other
// callers can't, so staff can't send under someone else's name.
func (a *App) setSender(r *fastglue.Request, opts *MessageSendOptions, userID uuid.UUID, sentBy string) {
	opts.SentByUserID = &userID
	viaKey, _ := r.RequestCtx.UserValue(middleware.ContextKeyViaAPIKey).(bool)
	if !viaKey {
		return
	}
	opts.SentByLabel = strings.TrimSpace(sentBy)
	if opts.SentByLabel == "" {
		opts.SentByLabel = "Automatic"
	}
	if len(opts.SentByLabel) > 100 {
		opts.SentByLabel = opts.SentByLabel[:100]
	}
}

// senderUser loads just a sender's name. Staff who have left keep their name on
// old messages, and nothing else about them goes to the client.
func (a *App) senderUser(userID uuid.UUID) *models.User {
	var user models.User
	if err := a.DB.Unscoped().Select("id", "full_name").Where("id = ?", userID).First(&user).Error; err != nil {
		return nil
	}
	return &user
}

// maxHeaderMediaBytes is WhatsApp's largest document size for a template header.
const maxHeaderMediaBytes = 100 * 1024 * 1024

// headerMediaLimit is WhatsApp's largest size for a template header of this type,
// so a header_media_url download never reads more than Meta would take.
func headerMediaLimit(headerType string) int64 {
	switch headerType {
	case "IMAGE":
		return 5 * 1024 * 1024
	case "VIDEO":
		return 16 * 1024 * 1024
	default:
		return maxHeaderMediaBytes
	}
}

// fetchHeaderMedia downloads a template header from a URL given with the send.
// The URL comes from the caller, so it goes through the server's SSRF-safe
// client (no private or internal addresses), only over http(s), with at most
// three redirects, and never reads more than limit bytes. On failure it returns
// the HTTP status to answer with.
func (a *App) fetchHeaderMedia(rawURL string, limit int64) ([]byte, string, int, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, "", fasthttp.StatusBadRequest, fmt.Errorf("header_media_url must be an http or https address")
	}
	if a.HTTPClient == nil {
		return nil, "", fasthttp.StatusInternalServerError, errors.New("failed to download header media from URL")
	}
	client := *a.HTTPClient
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return fmt.Errorf("too many redirects")
		}
		if next.URL.Scheme != "http" && next.URL.Scheme != "https" {
			return fmt.Errorf("redirect to a non-http address")
		}
		return nil
	}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, "", fasthttp.StatusBadRequest, fmt.Errorf("failed to download header media from URL: %s", err.Error())
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		return nil, "", fasthttp.StatusBadRequest, fmt.Errorf("header media URL returned status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		a.Log.Error("Failed to read header media from URL", "error", err)
		return nil, "", fasthttp.StatusInternalServerError, errors.New("failed to read header media from URL")
	}
	if int64(len(data)) > limit {
		return nil, "", fasthttp.StatusBadRequest, errors.New("header media is larger than WhatsApp allows")
	}
	mimeType := resp.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return data, mimeType, 0, nil
}

// DefaultSendOptions returns options suitable for agent UI sends
func DefaultSendOptions() MessageSendOptions {
	return MessageSendOptions{
		BroadcastWebSocket: true,
		DispatchWebhook:    true,
		TrackSLA:           false,
		Async:              true,
	}
}

// ChatbotSendOptions returns options suitable for chatbot sends
func ChatbotSendOptions() MessageSendOptions {
	return MessageSendOptions{
		BroadcastWebSocket: true,
		DispatchWebhook:    false,
		TrackSLA:           true,
		Async:              false,
		MarkIncomingRead:   true,
	}
}

// APISendOptions returns options suitable for API/template sends
func APISendOptions() MessageSendOptions {
	return MessageSendOptions{
		BroadcastWebSocket: false,
		DispatchWebhook:    true,
		TrackSLA:           false,
		Async:              true,
	}
}

// SLASendOptions returns options suitable for SLA system notifications
func SLASendOptions() MessageSendOptions {
	return MessageSendOptions{
		BroadcastWebSocket: true,
		DispatchWebhook:    false,
		TrackSLA:           false,
		Async:              false, // Sync to ensure message is sent before continuing
	}
}

// SendOutgoingMessage is the unified method for sending all types of WhatsApp messages.
// It handles: text, media (image/video/audio/document), interactive (buttons/list/cta_url), and template messages.
func (a *App) SendOutgoingMessage(ctx context.Context, req OutgoingMessageRequest, opts MessageSendOptions) (*models.Message, error) {
	// 1. Create message record
	msg := opts.ExistingMessage
	if msg == nil {
		msg = a.createOutgoingMessage(req, opts)

		// Save to database
		if err := a.DB.Create(msg).Error; err != nil {
			a.Log.Error("Failed to create message", "error", err)
			return nil, fmt.Errorf("failed to create message: %w", err)
		}
	}

	// 2. Define the send function based on message type
	sendFn := func(sendCtx context.Context) (string, error) {
		waAccount := a.toWhatsAppAccount(req.Account)
		rcpt := whatsapp.Recipient{Phone: req.Contact.PhoneNumber, BSUID: req.Contact.BSUID}

		// Get reply-to message ID if this is a reply
		var replyToMsgID string
		if req.ReplyToMessage != nil && req.ReplyToMessage.WhatsAppMessageID != "" {
			replyToMsgID = req.ReplyToMessage.WhatsAppMessageID
		}

		switch req.Type {
		case models.MessageTypeText:
			return a.WhatsApp.SendTextMessage(sendCtx, waAccount, rcpt, req.Content, replyToMsgID)

		case models.MessageTypeImage, models.MessageTypeVideo, models.MessageTypeAudio, models.MessageTypeDocument:
			// Upload media if MediaData is provided and MediaID is not set
			mediaID := req.MediaID
			if mediaID == "" && len(req.MediaData) > 0 {
				var err error
				mediaID, err = a.WhatsApp.UploadMedia(sendCtx, waAccount, req.MediaData, req.MediaMimeType, req.MediaFilename)
				if err != nil {
					return "", fmt.Errorf("failed to upload media: %w", err)
				}
			}
			// Send the appropriate media type
			switch req.Type {
			case models.MessageTypeImage:
				return a.WhatsApp.SendImageMessage(sendCtx, waAccount, rcpt, mediaID, req.Caption)
			case models.MessageTypeVideo:
				return a.WhatsApp.SendVideoMessage(sendCtx, waAccount, rcpt, mediaID, req.Caption)
			case models.MessageTypeAudio:
				return a.WhatsApp.SendAudioMessage(sendCtx, waAccount, rcpt, mediaID)
			default: // document
				return a.WhatsApp.SendDocumentMessage(sendCtx, waAccount, rcpt, mediaID, req.MediaFilename, req.Caption)
			}

		case models.MessageTypeInteractive:
			switch req.InteractiveType {
			case "cta_url":
				return a.WhatsApp.SendCTAURLButton(sendCtx, waAccount, rcpt, req.BodyText, req.ButtonText, req.URL)
			case "voice_call":
				return a.WhatsApp.SendVoiceCallButton(sendCtx, waAccount, rcpt, req.BodyText, req.DisplayText, req.TTLMinutes, req.VoiceCallPayload)
			default: // "button" or "list"
				return a.WhatsApp.SendInteractiveButtons(sendCtx, waAccount, rcpt, req.BodyText, req.Buttons)
			}

		case models.MessageTypeTemplate:
			if req.Template == nil {
				return "", fmt.Errorf("template is required for template messages")
			}
			components, err := whatsapp.BuildTemplateComponents(
				req.BodyParams,
				req.Template.HeaderType, req.Template.HeaderContent,
				req.HeaderParams,
				req.HeaderMediaID, req.HeaderMediaFilename,
			)
			if err != nil {
				return "", fmt.Errorf("failed to build template components: %w", err)
			}
			// Add auto-generated button components (Flow needs flow_token)
			flowComponents := whatsapp.AutoButtonComponents(req.Template.Buttons)
			components = append(components, flowComponents...)
			// Add URL/COPY_CODE button components with dynamic params
			buttonComponents := whatsapp.ButtonURLParamsToComponents(req.ButtonURLParams, req.Template.Buttons)
			components = append(components, buttonComponents...)
			return a.WhatsApp.SendTemplateMessage(sendCtx, waAccount, rcpt, req.Template.Name, req.Template.Language, components)

		case models.MessageTypeFlow:
			if req.FlowID == "" {
				return "", fmt.Errorf("flow ID is required for flow messages")
			}
			return a.WhatsApp.SendFlowMessage(sendCtx, waAccount, rcpt, req.FlowID, req.FlowHeader, req.BodyText, req.FlowCTA, req.FlowToken, req.FlowFirstScreen)

		default:
			return "", fmt.Errorf("unsupported message type: %s", req.Type)
		}
	}

	if msg.SentByLabel == "" && msg.SentByUserID != nil {
		msg.SentByUser = a.senderUser(*msg.SentByUserID)
	}

	// Before sending, so a send that fails straight away isn't then marked as fine.
	a.noteOutgoingOnContact(req.Contact, msg, opts.ExistingMessage == nil)

	// 3. Execute send (async or sync)
	if opts.Async {
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			asyncCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			wamid, sendErr := sendFn(asyncCtx)
			a.finalizeMessageSend(msg, req, opts, wamid, sendErr)
		}()
	} else {
		wamid, err := sendFn(ctx)
		a.finalizeMessageSend(msg, req, opts, wamid, err)
		// Nothing else is using the message yet, so the caller can see how it went.
		if err != nil {
			msg.Status = models.MessageStatusFailed
			msg.ErrorMessage = err.Error()
		} else {
			msg.Status = models.MessageStatusSent
			msg.WhatsAppMessageID = wamid
		}
	}

	// 4. Immediate actions (before send completes for async)
	if opts.BroadcastWebSocket && opts.ExistingMessage == nil {
		a.broadcastNewMessage(req.Account.OrganizationID, msg, req.Contact)
	}

	if opts.TrackSLA {
		a.UpdateContactChatbotMessage(req.Contact.ID)
	}

	// Update contact's last message
	preview := a.getMessagePreview(req)
	// A template's text is more use in the chat list than its name.
	if req.Type == models.MessageTypeTemplate && strings.TrimSpace(msg.Content) != "" {
		preview = truncateString(msg.Content, 100)
	}
	a.updateContactLastMessage(req.Contact, preview)

	return msg, nil
}

// ============================================================================
// Internal Helpers
// ============================================================================

// toWhatsAppAccount converts models.WhatsAppAccount to whatsapp.Account
func (a *App) toWhatsAppAccount(account *models.WhatsAppAccount) *whatsapp.Account {
	return account.ToWAAccount()
}

// createOutgoingMessage creates a Message model from the request
func (a *App) createOutgoingMessage(req OutgoingMessageRequest, opts MessageSendOptions) *models.Message {
	msg := &models.Message{
		BaseModel:       models.BaseModel{ID: uuid.New()},
		OrganizationID:  req.Account.OrganizationID,
		WhatsAppAccount: req.Account.Name,
		ContactID:       req.Contact.ID,
		Direction:       models.DirectionOutgoing,
		MessageType:     req.Type,
		Status:          models.MessageStatusPending,
		SentByUserID:    opts.SentByUserID,
		SentByLabel:     opts.SentByLabel,
	}

	// Set content based on message type
	switch req.Type {
	case models.MessageTypeText:
		msg.Content = req.Content

	case models.MessageTypeImage, models.MessageTypeVideo, models.MessageTypeAudio, models.MessageTypeDocument:
		msg.Content = req.Caption
		msg.MediaURL = req.MediaURL
		msg.MediaMimeType = req.MediaMimeType
		msg.MediaFilename = req.MediaFilename

	case models.MessageTypeInteractive:
		msg.Content = req.BodyText
		msg.InteractiveData = a.buildInteractiveData(req)

	case models.MessageTypeFlow:
		msg.Content = req.BodyText
		msg.InteractiveData = models.JSONB{
			"type":        "flow",
			"body":        req.BodyText,
			"button_text": req.FlowCTA,
			"flow_id":     req.FlowID,
		}

	case models.MessageTypeTemplate:
		if req.Template != nil {
			// Store actual rendered content instead of just template name
			content := templateutil.ReplaceWithStringParams(req.Template.BodyContent, req.BodyParams)
			if content == "" {
				content = fmt.Sprintf("[Template: %s]", req.Template.DisplayName)
			}
			msg.Content = content
			msg.TemplateName = req.Template.Name
			msg.Metadata = models.JSONB{
				"template_name": req.Template.Name,
				"template_id":   req.Template.ID.String(),
			}
			// Store header media so it renders in the chat bubble
			if req.MediaURL != "" {
				msg.MediaURL = req.MediaURL
				msg.MediaMimeType = req.MediaMimeType
				// Persist the DOCUMENT header filename too, otherwise the chat
				// bubble falls back to the literal "Document" label even though
				// the recipient received the file with its real name (the name
				// is only put on the outgoing Meta payload, never stored).
				msg.MediaFilename = req.HeaderMediaFilename
			}
			// Store template buttons so they render in the chat bubble
			if len(req.Template.Buttons) > 0 {
				msg.InteractiveData = a.buildInteractiveData(req)
			}
		}
	}

	if len(opts.Metadata) > 0 {
		if msg.Metadata == nil {
			msg.Metadata = models.JSONB{}
		}
		maps.Copy(msg.Metadata, opts.Metadata)
	}

	// Handle reply context
	if req.ReplyToMessage != nil {
		msg.IsReply = true
		replyID := req.ReplyToMessage.ID
		msg.ReplyToMessageID = &replyID
	}

	return msg
}

// buildInteractiveData creates the InteractiveData JSONB for interactive and template messages
func (a *App) buildInteractiveData(req OutgoingMessageRequest) models.JSONB {
	// Template buttons: stored as JSONBArray on Template.Buttons
	// Resolve dynamic URL params (e.g., {{1}}) before storing
	if req.Template != nil && len(req.Template.Buttons) > 0 {
		buttons := make([]any, len(req.Template.Buttons))
		for i, btn := range req.Template.Buttons {
			btnMap, ok := btn.(map[string]any)
			if !ok {
				buttons[i] = btn
				continue
			}
			resolved := make(map[string]any, len(btnMap))
			maps.Copy(resolved, btnMap)
			if resolved["type"] == "URL" {
				if urlStr, ok := resolved["url"].(string); ok {
					idx := fmt.Sprintf("%d", i)
					if val, exists := req.ButtonURLParams[idx]; exists {
						resolved["url"] = templateutil.ParameterPattern.ReplaceAllString(urlStr, val)
					}
				}
			}
			buttons[i] = resolved
		}
		return models.JSONB{
			"type":    "button",
			"buttons": buttons,
		}
	}

	switch req.InteractiveType {
	case "cta_url":
		return models.JSONB{
			"type":        "cta_url",
			"body":        req.BodyText,
			"button_text": req.ButtonText,
			"url":         req.URL,
		}
	case "voice_call":
		// Don't store the payload — it carries server-only context (the
		// originating agent id) and the chat history doesn't need it.
		out := models.JSONB{
			"type":         "voice_call",
			"body":         req.BodyText,
			"display_text": req.DisplayText,
		}
		if req.TTLMinutes > 0 {
			out["ttl_minutes"] = req.TTLMinutes
		}
		return out
	case "list":
		rows := make([]any, len(req.Buttons))
		for i, btn := range req.Buttons {
			rows[i] = map[string]string{"id": btn.ID, "title": btn.Title}
		}
		return models.JSONB{
			"type": "list",
			"body": req.BodyText,
			"rows": rows,
		}
	default: // "button"
		buttons := make([]any, len(req.Buttons))
		for i, btn := range req.Buttons {
			buttons[i] = map[string]string{"id": btn.ID, "title": btn.Title}
		}
		return models.JSONB{
			"type":    "button",
			"body":    req.BodyText,
			"buttons": buttons,
		}
	}
}

// finalizeMessageSend updates message status and triggers post-send actions
func (a *App) finalizeMessageSend(msg *models.Message, req OutgoingMessageRequest, opts MessageSendOptions, wamid string, err error) {
	// Use Where instead of Model(msg) to avoid mutating the shared msg struct,
	// which may be read concurrently by the caller when sending is async.
	if err != nil {
		errMsg := err.Error()

		a.DB.Model(&models.Message{}).Where("id = ?", msg.ID).Updates(map[string]any{
			"status":        models.MessageStatusFailed,
			"error_message": errMsg,
		})
		a.Log.Error("Failed to send message", "error", err, "message_id", msg.ID, "type", msg.MessageType)
		a.markContactSendFailed(msg)
		a.dispatchStatusEvent(msg, models.MessageStatusFailed, 0, errMsg)

		// Broadcast failure status via WebSocket so frontend updates immediately
		if opts.BroadcastWebSocket && a.WSHub != nil {
			a.WSHub.BroadcastToOrg(req.Account.OrganizationID, websocket.WSMessage{
				Type: websocket.TypeStatusUpdate,
				Payload: map[string]any{
					"message_id":    msg.ID,
					"contact_id":    req.Contact.ID,
					"status":        models.MessageStatusFailed,
					"error_message": errMsg,
				},
			})
		}
		return
	}

	a.DB.Model(&models.Message{}).Where("id = ?", msg.ID).Updates(map[string]any{
		"status":               models.MessageStatusSent,
		"whats_app_message_id": wamid,
	})
	a.Log.Info("Message sent", "message_id", msg.ID, "wa_message_id", wamid, "type", msg.MessageType)

	// Dispatch webhook for successful send
	if opts.DispatchWebhook {
		a.dispatchMessageSentWebhook(req.Account, req.Contact, msg)
	}

	// Broadcast status update via WebSocket
	if opts.BroadcastWebSocket && a.WSHub != nil {
		a.WSHub.BroadcastToOrg(req.Account.OrganizationID, websocket.WSMessage{
			Type: websocket.TypeStatusUpdate,
			Payload: map[string]any{
				"message_id": msg.ID,
				"contact_id": req.Contact.ID,
				"status":     models.MessageStatusSent,
				"wamid":      wamid,
			},
		})
	}

	// Mark the contact's incoming messages as read once a chatbot reply has
	// gone out. Keeps the agent's contact-list unread count clean for
	// conversations the bot is auto-handling. See issue #280.
	if opts.MarkIncomingRead {
		a.markMessagesAsRead(req.Account.OrganizationID, req.Contact.ID, req.Contact)
	}
}

// broadcastNewMessage broadcasts a new message via WebSocket
func (a *App) broadcastNewMessage(orgID uuid.UUID, msg *models.Message, contact *models.Contact) {
	if a.WSHub == nil {
		return
	}

	var assignedUserIDStr string
	if contact.AssignedUserID != nil {
		assignedUserIDStr = contact.AssignedUserID.String()
	}
	profileName := contact.ProfileName
	if a.ShouldMaskPhoneNumbers(orgID) {
		profileName = utils.MaskIfPhoneNumber(profileName)
	}

	payload := map[string]any{
		"id":               msg.ID.String(),
		"contact_id":       contact.ID.String(),
		"sent_by_label":    msg.SentByLabel,
		"assigned_user_id": assignedUserIDStr,
		"profile_name":     profileName,
		"direction":        msg.Direction,
		"message_type":     msg.MessageType,
		"content":          map[string]string{"body": msg.Content},
		"media_url":        messageMediaURL(msg),
		"media_mime_type":  msg.MediaMimeType,
		"media_filename":   msg.MediaFilename,
		"interactive_data": msg.InteractiveData,
		"status":           msg.Status,
		"wamid":            msg.WhatsAppMessageID,
		"created_at":       msg.CreatedAt,
		"updated_at":       msg.UpdatedAt,
		"is_reply":         msg.IsReply,
	}

	if msg.SentByUser != nil {
		payload["sent_by_name"] = msg.SentByUser.FullName
		payload["sent_by_user_id"] = msg.SentByUser.ID.String()
	}
	if receivedAt := receivedAtFrom(msg.Metadata); receivedAt != nil {
		payload["received_at"] = receivedAt
	}

	// Add interactive data
	if msg.InteractiveData != nil {
		payload["interactive_data"] = msg.InteractiveData
	}

	// Add reply context
	if msg.IsReply && msg.ReplyToMessageID != nil {
		payload["reply_to_message_id"] = msg.ReplyToMessageID.String()

		// Include reply preview for UI
		var replyToMsg models.Message
		if err := a.DB.First(&replyToMsg, msg.ReplyToMessageID).Error; err == nil {
			payload["reply_to_message"] = map[string]any{
				"id":           replyToMsg.ID.String(),
				"content":      map[string]string{"body": replyToMsg.Content},
				"message_type": replyToMsg.MessageType,
				"direction":    replyToMsg.Direction,
			}
		}
	}

	a.WSHub.BroadcastToOrg(orgID, websocket.WSMessage{
		Type:    websocket.TypeNewMessage,
		Payload: payload,
	})
}

// broadcastReactionUpdate broadcasts a reaction update via WebSocket
func (a *App) broadcastReactionUpdate(orgID uuid.UUID, messageID, contactID uuid.UUID, reactions any) {
	if a.WSHub == nil {
		return
	}
	a.WSHub.BroadcastToOrg(orgID, websocket.WSMessage{
		Type: "reaction_update",
		Payload: map[string]any{
			"message_id": messageID.String(),
			"contact_id": contactID.String(),
			"reactions":  reactions,
		},
	})
}

// dispatchMessageSentWebhook dispatches webhook for message.sent event
func (a *App) dispatchMessageSentWebhook(account *models.WhatsAppAccount, contact *models.Contact, msg *models.Message) {
	var sentByUserID string
	if msg.SentByUserID != nil {
		sentByUserID = msg.SentByUserID.String()
	}

	a.DispatchWebhook(account.OrganizationID, models.WebhookEventMessageSent, MessageEventData{
		MessageID:       msg.ID.String(),
		ContactID:       contact.ID.String(),
		ContactPhone:    contact.PhoneNumber,
		ContactName:     contact.ProfileName,
		MessageType:     msg.MessageType,
		Content:         msg.Content,
		MediaURL:        messageMediaURL(msg),
		MediaMimeType:   msg.MediaMimeType,
		MediaFilename:   msg.MediaFilename,
		WhatsAppAccount: account.Name,
		Direction:       models.DirectionOutgoing,
		SentByUserID:    sentByUserID,
	})
}

// noteOutgoingOnContact records who replied last. Only a staff reply ends the
// patient's wait: a reminder going out doesn't answer their question, and a held
// message written earlier doesn't answer what they've just asked.
func (a *App) noteOutgoingOnContact(contact *models.Contact, msg *models.Message, endsWait bool) {
	updates := map[string]any{
		"last_direction":   models.DirectionOutgoing,
		"last_send_failed": false,
	}
	switch {
	case msg.SentByLabel != "":
		updates["last_reply_by"] = msg.SentByLabel
	case msg.SentByUser != nil:
		updates["last_reply_by"] = msg.SentByUser.FullName
		if endsWait {
			updates["waiting_since"] = nil
		}
	}
	a.DB.Model(contact).Updates(updates)
}

// markContactSendFailed shows the failure in the chat list, unless something
// newer has gone out since.
func (a *App) markContactSendFailed(msg *models.Message) {
	var newer int64
	a.DB.Model(&models.Message{}).
		Where("contact_id = ? AND direction = ? AND created_at > ?", msg.ContactID, models.DirectionOutgoing, msg.CreatedAt).
		Count(&newer)
	if newer == 0 {
		a.DB.Model(&models.Contact{}).Where("id = ?", msg.ContactID).Update("last_send_failed", true)
	}
}

// updateContactLastMessage updates contact's last_message_at and preview
func (a *App) updateContactLastMessage(contact *models.Contact, preview string) {
	a.DB.Model(contact).Updates(map[string]any{
		"last_message_at":      time.Now(),
		"last_message_preview": preview,
	})
}

// getMessagePreview returns a preview string for the message
func (a *App) getMessagePreview(req OutgoingMessageRequest) string {
	switch req.Type {
	case models.MessageTypeText:
		return truncateString(req.Content, 100)
	case models.MessageTypeImage:
		if req.Caption != "" {
			return truncateString(req.Caption, 100)
		}
		return "[Image]"
	case models.MessageTypeVideo:
		if req.Caption != "" {
			return truncateString(req.Caption, 100)
		}
		return "[Video]"
	case models.MessageTypeAudio:
		return "[Audio]"
	case models.MessageTypeDocument:
		if req.MediaFilename != "" {
			return "[Document: " + req.MediaFilename + "]"
		}
		return "[Document]"
	case models.MessageTypeInteractive:
		return truncateString(req.BodyText, 100)
	case models.MessageTypeFlow:
		return truncateString(req.BodyText, 100)
	case models.MessageTypeTemplate:
		if req.Template != nil {
			return fmt.Sprintf("[Template: %s]", req.Template.DisplayName)
		}
		return "[Template]"
	default:
		return "[Message]"
	}
}

// ============================================================================
// HTTP Handlers
// ============================================================================

// SendTemplateMessageRequest represents the request to send a template message
type SendTemplateMessageRequest struct {
	ContactID      string            `json:"contact_id"`
	PhoneNumber    string            `json:"phone_number"`    // Alternative to contact_id - send to phone directly
	TemplateName   string            `json:"template_name"`   // Template name
	Language       string            `json:"language"`        // With template_name: which language, when several share the name
	TemplateID     string            `json:"template_id"`     // Alternative: template UUID
	TemplateParams map[string]string `json:"template_params"` // Named or positional params
	ButtonParams   map[string]string `json:"button_params"`   // Button index -> dynamic URL param value
	SentBy         string            `json:"sent_by"`         // API keys only: who to show as the sender
	AccountName    string            `json:"account_name"`    // Optional: specific WhatsApp account

	// Header media for templates with IMAGE/VIDEO/DOCUMENT headers.
	// Three options (in priority order):
	//   1. header_media_id  — pre-uploaded WhatsApp media ID (skip upload)
	//   2. header_media_url — URL to fetch the media from (server downloads & uploads to WhatsApp)
	//   3. multipart header_file — raw file upload via multipart/form-data
	HeaderMediaID       string `json:"header_media_id"`       // Already-uploaded WhatsApp media ID
	HeaderMediaURL      string `json:"header_media_url"`      // URL to download media from
	HeaderMediaFilename string `json:"header_media_filename"` // Filename — required by Meta for DOCUMENT headers (#351)

	// Header text parameter values for TEXT headers that contain a {{var}}.
	// Meta only permits one variable in a TEXT header. Keyed by the variable's
	// name (named templates) or by "1" (positional). Optional — if absent, the
	// value is looked up in TemplateParams as a fallback.
	HeaderParams map[string]string `json:"header_params"`
}

// SendTemplateMessage sends a template message to a contact or phone number.
// Accepts either JSON body or multipart/form-data (when a header media file is included).
func (a *App) SendTemplateMessage(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceChat, models.ActionWrite)
	if err != nil {
		return nil
	}

	var req SendTemplateMessageRequest
	var headerFileData []byte
	var headerFileMimeType string
	var headerFileFilename string

	contentType := string(r.RequestCtx.Request.Header.ContentType())
	if strings.HasPrefix(contentType, "multipart/form-data") {
		// Parse multipart form — used when template has a media header
		form, err := r.RequestCtx.MultipartForm()
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid multipart form", nil, "")
		}
		if v := form.Value["contact_id"]; len(v) > 0 {
			req.ContactID = v[0]
		}
		if v := form.Value["phone_number"]; len(v) > 0 {
			req.PhoneNumber = v[0]
		}
		if v := form.Value["template_name"]; len(v) > 0 {
			req.TemplateName = v[0]
		}
		if v := form.Value["template_id"]; len(v) > 0 {
			req.TemplateID = v[0]
		}
		if v := form.Value["language"]; len(v) > 0 {
			req.Language = v[0]
		}
		if v := form.Value["account_name"]; len(v) > 0 {
			req.AccountName = v[0]
		}
		if v := form.Value["sent_by"]; len(v) > 0 {
			req.SentBy = v[0]
		}
		// Parse template_params from JSON string
		if v := form.Value["template_params"]; len(v) > 0 && v[0] != "" {
			if err := json.Unmarshal([]byte(v[0]), &req.TemplateParams); err != nil {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid template_params JSON", nil, "")
			}
		}
		// Parse button_params from JSON string
		if v := form.Value["button_params"]; len(v) > 0 && v[0] != "" {
			if err := json.Unmarshal([]byte(v[0]), &req.ButtonParams); err != nil {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid button_params JSON", nil, "")
			}
		}
		// Parse header_params from JSON string
		if v := form.Value["header_params"]; len(v) > 0 && v[0] != "" {
			if err := json.Unmarshal([]byte(v[0]), &req.HeaderParams); err != nil {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid header_params JSON", nil, "")
			}
		}
		// Read header media file
		if files := form.File["header_file"]; len(files) > 0 {
			fh := files[0]
			f, err := fh.Open()
			if err != nil {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Failed to read header file", nil, "")
			}
			defer f.Close() //nolint:errcheck
			headerFileData, err = io.ReadAll(f)
			if err != nil {
				a.Log.Error("Failed to read header file", "error", err)
				return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to read header file", nil, "")
			}
			headerFileMimeType = fh.Header.Get("Content-Type")
			if headerFileMimeType == "" {
				headerFileMimeType = "application/octet-stream"
			}
			headerFileFilename = fh.Filename
		}
		if v := form.Value["header_media_filename"]; len(v) > 0 {
			req.HeaderMediaFilename = v[0]
		}
	} else {
		if err := a.decodeRequest(r, &req); err != nil {
			return nil
		}
	}

	// Must have either contact_id or phone_number
	if req.ContactID == "" && req.PhoneNumber == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Either contact_id or phone_number is required", nil, "")
	}

	// Must have either template_name or template_id
	if req.TemplateName == "" && req.TemplateID == "" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Either template_name or template_id is required", nil, "")
	}

	// Get template
	var template models.Template
	if req.TemplateID != "" {
		templateID, err := uuid.Parse(req.TemplateID)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid template_id", nil, "")
		}
		t, err := findByIDAndOrg[models.Template](a.DB, r, templateID, orgID, "Template")
		if err != nil {
			return nil
		}
		template = *t
	} else {
		// Meta allows one name in several languages and on several numbers, so an
		// approved template on the right number wins over whichever came first.
		lookup := a.DB.Where("name = ? AND organization_id = ?", req.TemplateName, orgID)
		if req.Language != "" {
			lookup = lookup.Where("language = ?", req.Language)
		}
		if req.AccountName != "" {
			lookup = lookup.Order(clause.Expr{SQL: "CASE WHEN whats_app_account = ? THEN 0 ELSE 1 END", Vars: []any{req.AccountName}})
		}
		if err := lookup.Order("CASE WHEN status = 'APPROVED' THEN 0 ELSE 1 END, updated_at DESC").First(&template).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Template not found", nil, "")
		}
	}

	// Check template is approved
	if template.Status != "APPROVED" {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, fmt.Sprintf("Template is not approved (status: %s)", template.Status), nil, "")
	}

	// Get contact or use phone number directly
	var contact *models.Contact

	if req.ContactID != "" {
		cID, err := uuid.Parse(req.ContactID)
		if err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid contact_id", nil, "")
		}
		// Users without full contact access only reach their assigned contacts, as in SendMessage.
		var c models.Contact
		if err := a.scopeAssignedContact(a.DB.Where("id = ? AND organization_id = ?", cID, orgID), userID, orgID).First(&c).Error; err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Contact not found", nil, "")
		}
		contact = &c
	} else {
		// Find or create contact from phone number
		phoneNumber := utils.NormalizePhone(req.PhoneNumber, a.defaultCountryCode(orgID))
		if phoneNumber == "" {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "A valid phone_number is required", nil, "")
		}
		var c models.Contact
		err := a.DB.Where("phone_number = ? AND organization_id = ?", phoneNumber, orgID).First(&c).Error
		if err == nil {
			// An existing chat: same rule as sending by contact_id.
			var scoped int64
			a.scopeAssignedContact(a.DB.Model(&models.Contact{}).Where("id = ?", c.ID), userID, orgID).Count(&scoped)
			if scoped == 0 {
				return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Contact not found", nil, "")
			}
		} else {
			// Contact not found, create new one
			c = models.Contact{
				BaseModel:      models.BaseModel{ID: uuid.New()},
				OrganizationID: orgID,
				PhoneNumber:    phoneNumber,
			}
			if err := a.DB.Create(&c).Error; err != nil {
				a.Log.Error("Failed to create contact", "error", err, "phone", phoneNumber)
				return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to create contact", nil, "")
			}
			a.Log.Info("Contact created from API", "contact_id", c.ID, "phone", phoneNumber)
		}
		contact = &c
	}

	// Determine which WhatsApp account to use (explicit > template > contact > default)
	accountName := req.AccountName
	if accountName == "" {
		accountName = template.WhatsAppAccount
	}
	if accountName == "" && contact != nil {
		accountName = contact.WhatsAppAccount
	}

	account, err := a.resolveWhatsAppAccount(orgID, accountName)
	if err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, err.Error(), nil, "")
	}

	// Extract parameter names and resolve values
	paramNames := templateutil.ExtParamNames(template.BodyContent)
	bodyParams := templateutil.ResolveParamsFromMap(paramNames, req.TemplateParams)

	// Validate that all required parameters are provided
	if len(paramNames) > 0 {
		var missingParams []string
		for i, name := range paramNames {
			if i >= len(bodyParams) || bodyParams[i] == "" {
				missingParams = append(missingParams, name)
			}
		}
		if len(missingParams) > 0 {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
				fmt.Sprintf("Missing template parameters: %s. Expected parameters: %v", strings.Join(missingParams, ", "), paramNames),
				nil, "")
		}
	}

	// Validate the header variable (TEXT headers only). Meta allows at most one
	// variable in a TEXT header — surface a clean 400 if it's missing.
	if template.HeaderType == "TEXT" {
		headerNames := templateutil.ExtParamNames(template.HeaderContent)
		if len(headerNames) > 1 {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
				fmt.Sprintf("Template header text contains %d variables; Meta allows at most 1", len(headerNames)),
				nil, "")
		}
		if len(headerNames) == 1 {
			name := headerNames[0]
			if req.HeaderParams[name] == "" && req.TemplateParams[name] == "" {
				return r.SendErrorEnvelope(fasthttp.StatusBadRequest,
					fmt.Sprintf("Missing header parameter %q. Pass it in header_params or template_params.", name),
					nil, "")
			}
		}
	}

	// Resolve header media for templates with IMAGE/VIDEO/DOCUMENT headers.
	// Priority: header_media_id > header_media_url > multipart header_file
	var headerMediaID string
	var headerMediaData []byte
	var headerMimeType string
	if template.HeaderType == "IMAGE" || template.HeaderType == "VIDEO" || template.HeaderType == "DOCUMENT" {
		if req.HeaderMediaID != "" {
			// Option 1: Pre-uploaded WhatsApp media ID — use directly (no local preview)
			headerMediaID = req.HeaderMediaID
		} else if req.HeaderMediaURL != "" {
			// Option 2: Download from URL, then upload to WhatsApp
			data, mimeType, status, err := a.fetchHeaderMedia(req.HeaderMediaURL, headerMediaLimit(template.HeaderType))
			if err != nil {
				return r.SendErrorEnvelope(status, userMessage(err), nil, "")
			}
			headerMediaData, headerMimeType = data, mimeType
		} else if len(headerFileData) > 0 {
			// Option 3: Multipart file upload
			headerMediaData = headerFileData
			headerMimeType = headerFileMimeType
		} else {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, fmt.Sprintf("This template needs a %s header, but none was given", strings.ToLower(template.HeaderType)), nil, "")
		}

		// Upload to WhatsApp if we have raw data (options 2 & 3)
		if len(headerMediaData) > 0 {
			waAcct := a.toWhatsAppAccount(account)
			mediaID, err := a.WhatsApp.UploadMedia(context.Background(), waAcct, headerMediaData, headerMimeType, "header")
			if err != nil {
				a.Log.Error("Failed to upload template header media", "error", err)
				return r.SendErrorEnvelope(fasthttp.StatusBadGateway, "WhatsApp refused the header media: "+err.Error(), nil, "")
			}
			headerMediaID = mediaID
		}
	}

	// Save header media locally so it can be served for chat preview
	var headerLocalPath string
	if len(headerMediaData) > 0 {
		localPath, err := a.saveMediaLocally(headerMediaData, headerMimeType, "header")
		if err != nil {
			a.Log.Error("Failed to save template header media locally", "error", err)
			// Non-fatal — message will still send, just won't show preview
		} else {
			headerLocalPath = localPath
		}
	}

	// Check marketing opt-out
	if contact.MarketingOptOut && strings.EqualFold(template.Category, "MARKETING") {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Contact has opted out of marketing messages", nil, "")
	}

	// For authentication templates with OTP COPY_CODE buttons, Meta expects
	// a button component with sub_type "url" and the OTP code as a text parameter.
	// Auto-populate from template_params["1"] so callers don't need button_params.
	buttonParams := req.ButtonParams
	if strings.EqualFold(template.Category, "AUTHENTICATION") && len(buttonParams) == 0 {
		if code, ok := req.TemplateParams["1"]; ok && code != "" {
			for i, raw := range template.Buttons {
				if btn, ok := raw.(map[string]any); ok {
					btnType, _ := btn["type"].(string)
					if strings.EqualFold(btnType, "OTP") {
						if buttonParams == nil {
							buttonParams = make(map[string]string)
						}
						buttonParams[fmt.Sprintf("%d", i)] = code
						break
					}
				}
			}
		}
	}

	// Resolve filename for DOCUMENT headers — required by Meta (#351).
	// Caller-supplied wins, then the multipart filename.
	headerMediaFilename := req.HeaderMediaFilename
	if headerMediaFilename == "" {
		headerMediaFilename = headerFileFilename
	}
	if headerMediaFilename == "" && req.HeaderMediaURL != "" {
		if mediaURL, err := url.Parse(req.HeaderMediaURL); err == nil {
			headerMediaFilename = path.Base(mediaURL.Path)
			if headerMediaFilename == "." || headerMediaFilename == "/" {
				headerMediaFilename = ""
			}
		}
	}

	// Send using unified message sender
	msgReq := OutgoingMessageRequest{
		Account:             account,
		Contact:             contact,
		Type:                models.MessageTypeTemplate,
		Template:            &template,
		BodyParams:          req.TemplateParams,
		HeaderParams:        req.HeaderParams,
		HeaderMediaID:       headerMediaID,
		HeaderMediaFilename: headerMediaFilename,
		MediaURL:            headerLocalPath,
		MediaMimeType:       headerMimeType,
		ButtonURLParams:     buttonParams,
	}

	opts := DefaultSendOptions()
	a.setSender(r, &opts, userID, req.SentBy)
	// An integration waits for the answer, so a refusal from Meta reaches it now
	// instead of looking sent.
	viaKey, _ := r.RequestCtx.UserValue(middleware.ContextKeyViaAPIKey).(bool)
	if viaKey {
		opts.Async = false
	}

	ctx := context.Background()
	message, err := a.SendOutgoingMessage(ctx, msgReq, opts)
	if err != nil {
		a.Log.Error("Failed to send template message", "error", err)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to send template message", nil, "")
	}
	if viaKey && message.Status == models.MessageStatusFailed {
		return r.SendErrorEnvelope(fasthttp.StatusBadGateway, "WhatsApp refused this message: "+message.ErrorMessage, nil, "")
	}

	// Build full message response (same shape as SendMessage)
	response := MessageResponse{
		ID:              message.ID,
		ContactID:       message.ContactID,
		Direction:       message.Direction,
		MessageType:     message.MessageType,
		Content:         map[string]string{"body": message.Content},
		InteractiveData: message.InteractiveData,
		MediaURL:        message.MediaURL,
		MediaMimeType:   message.MediaMimeType,
		MediaFilename:   message.MediaFilename,
		Status:          message.Status,
		IsReply:         message.IsReply,
		WAMID:           message.WhatsAppMessageID,
		WhatsAppAccount: message.WhatsAppAccount,
		CreatedAt:       message.CreatedAt,
		UpdatedAt:       message.UpdatedAt,
	}
	applySenderFields(&response, message)
	return r.SendEnvelope(response)
}
