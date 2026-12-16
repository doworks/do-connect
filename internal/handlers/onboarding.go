package handlers

import (
	"encoding/json"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shridarpatil/whatomate/internal/models"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The setup wizard a company sees after signing up by itself. Companies made
// any other way never see it.

const onboardingSteps = 4

var onboardingIndustries = map[string]bool{"clinic": true, "school": true, "retail": true, "other": true}

// OnboardingState is what the setup wizard shows.
type OnboardingState struct {
	Applies           bool       `json:"applies"`
	Completed         bool       `json:"completed"`
	Step              int        `json:"step"`
	CompanyName       string     `json:"company_name"`
	Country           string     `json:"country"`
	Timezone          string     `json:"timezone"`
	Industry          string     `json:"industry"`
	WhatsAppConnected bool       `json:"whatsapp_connected"`
	TrialEndsAt       *time.Time `json:"trial_ends_at,omitempty"`
	TrialDays         int        `json:"trial_days"`
	TrialDaysLeft     int        `json:"trial_days_left"`
}

func (a *App) onboardingState(org *models.Organization) OnboardingState {
	s := OnboardingState{
		Applies:     org.SelfSignup,
		Completed:   org.OnboardingCompletedAt != nil,
		Step:        org.OnboardingStep,
		CompanyName: org.Name,
		TrialEndsAt: org.TrialEndsAt,
		TrialDays:   a.Config.Cloud.TrialDays,
	}
	if s.Step < 1 {
		s.Step = 1
	}
	if s.Step > onboardingSteps {
		s.Step = onboardingSteps
	}
	if org.Settings != nil {
		s.Country, _ = org.Settings["country"].(string)
		s.Timezone, _ = org.Settings["timezone"].(string)
		s.Industry, _ = org.Settings["industry"].(string)
	}
	if org.TrialEndsAt != nil {
		left := time.Until(*org.TrialEndsAt).Hours() / 24
		s.TrialDaysLeft = int(math.Max(0, math.Ceil(left)))
	}
	var accounts int64
	a.DB.Model(&models.WhatsAppAccount{}).Where("organization_id = ?", org.ID).Count(&accounts)
	s.WhatsAppConnected = accounts > 0
	return s
}

// GetOnboarding returns the setup wizard's state for the current company.
// Only people who may manage the company (its admins) can see it.
func (a *App) GetOnboarding(r *fastglue.Request) error {
	orgID, _, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionWrite)
	if err != nil {
		return nil
	}
	var org models.Organization
	if err := a.DB.Where("id = ?", orgID).First(&org).Error; err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Organization not found", nil, "")
	}
	return r.SendEnvelope(a.onboardingState(&org))
}

// UpdateOnboardingRequest saves wizard answers; every field is optional.
type UpdateOnboardingRequest struct {
	Step        *int    `json:"step"`
	Completed   *bool   `json:"completed"`
	CompanyName *string `json:"company_name"`
	Country     *string `json:"country"`
	Timezone    *string `json:"timezone"`
	Industry    *string `json:"industry"`
}

// UpdateOnboarding saves the wizard's answers. The time zone goes to the same
// place as the Settings page's, so reports and calling hours use it.
func (a *App) UpdateOnboarding(r *fastglue.Request) error {
	orgID, userID, err := a.requireAuth(r, models.ResourceOrganizations, models.ActionWrite)
	if err != nil {
		return nil
	}
	var req UpdateOnboardingRequest
	if err := json.Unmarshal(r.RequestCtx.PostBody(), &req); err != nil {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Invalid request body", nil, "")
	}

	if req.Step != nil && (*req.Step < 1 || *req.Step > onboardingSteps) {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Unknown setup step", nil, "")
	}
	if req.CompanyName != nil {
		name := strings.TrimSpace(*req.CompanyName)
		if name == "" || utf8.RuneCountInString(name) > 255 {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Enter your company name", nil, "")
		}
		req.CompanyName = &name
	}
	if req.Country != nil {
		c := strings.ToUpper(strings.TrimSpace(*req.Country))
		if len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z' {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose your country", nil, "")
		}
		req.Country = &c
	}
	if req.Timezone != nil {
		tz := strings.TrimSpace(*req.Timezone)
		if tz == "" || strings.EqualFold(tz, "local") {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose your time zone", nil, "")
		}
		if _, err := time.LoadLocation(tz); err != nil {
			return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose your time zone", nil, "")
		}
		req.Timezone = &tz
	}
	if req.Industry != nil && !onboardingIndustries[*req.Industry] {
		return r.SendErrorEnvelope(fasthttp.StatusBadRequest, "Choose what kind of business you are", nil, "")
	}

	var org models.Organization
	var notApplicable bool
	var before map[string]any
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", orgID).First(&org).Error; err != nil {
			return err
		}
		if !org.SelfSignup {
			notApplicable = true
			return nil
		}
		if org.Settings == nil {
			org.Settings = models.JSONB{}
		}
		before = map[string]any{
			"name": org.Name, "country": org.Settings["country"],
			"timezone": org.Settings["timezone"], "industry": org.Settings["industry"],
		}
		if req.CompanyName != nil {
			org.Name = *req.CompanyName
		}
		if req.Country != nil {
			org.Settings["country"] = *req.Country
		}
		if req.Timezone != nil {
			org.Settings["timezone"] = *req.Timezone
		}
		if req.Industry != nil {
			org.Settings["industry"] = *req.Industry
		}
		if req.Step != nil {
			org.OnboardingStep = *req.Step
		}
		if req.Completed != nil && *req.Completed && org.OnboardingCompletedAt == nil {
			now := time.Now()
			org.OnboardingCompletedAt = &now
		}
		return tx.Model(&org).Select("name", "settings", "onboarding_step", "onboarding_completed_at").Updates(&org).Error
	})
	if err != nil {
		a.Log.Error("Failed to save setup", "error", err, "org_id", orgID)
		return r.SendErrorEnvelope(fasthttp.StatusInternalServerError, "Failed to save", nil, "")
	}
	if notApplicable {
		return r.SendErrorEnvelope(fasthttp.StatusNotFound, "Setup isn't available for this company", nil, "")
	}

	if req.CompanyName != nil || req.Country != nil || req.Timezone != nil || req.Industry != nil {
		a.logAudit(orgID, userID, models.ResourceSettingsGeneral, orgID, models.AuditActionUpdated, before, map[string]any{
			"name": org.Name, "country": org.Settings["country"],
			"timezone": org.Settings["timezone"], "industry": org.Settings["industry"],
		})
	}
	return r.SendEnvelope(a.onboardingState(&org))
}
