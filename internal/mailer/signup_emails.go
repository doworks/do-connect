package mailer

import (
	"bytes"
	"html/template"
	"strconv"
	"strings"
)

// The sign-up emails, in English and Arabic. lang is "ar" for Arabic; any
// other value gives English.

type emailText struct {
	Subject  string
	Greeting string
	Lines    []string
	Code     string
	LinkText string
	Link     string
	Footer   string
}

// VerificationCode is the email carrying the 6-digit code that confirms a new
// sign-up.
func VerificationCode(lang, to, name, code, product string, minutes int) Message {
	mins := strconv.Itoa(minutes)
	var e emailText
	if lang == "ar" {
		e = emailText{
			Subject:  "رمز التحقق في " + product + ": " + code,
			Greeting: greetingAR(name),
			Lines:    []string{"رمز تأكيد بريدك الإلكتروني هو:"},
			Code:     code,
			Footer:   "الرمز صالح لمدة " + mins + " دقيقة. إذا لم تقم بالتسجيل في " + product + "، يمكنك تجاهل هذه الرسالة.",
		}
	} else {
		e = emailText{
			Subject:  "Your " + product + " code: " + code,
			Greeting: greetingEN(name),
			Lines:    []string{"Your code to confirm your email address is:"},
			Code:     code,
			Footer:   "It works for " + mins + " minutes. If you didn't sign up for " + product + ", you can ignore this email.",
		}
	}
	return render(lang, to, e)
}

// AlreadyRegistered goes to an address that is already in use when someone
// signs up with it again. name is the existing account's own name, never the
// one typed on the sign-up form.
func AlreadyRegistered(lang, to, name, signInURL, product string) Message {
	var e emailText
	if lang == "ar" {
		e = emailText{
			Subject:  "لديك حساب في " + product + " بالفعل",
			Greeting: greetingAR(name),
			Lines: []string{
				"حاول أحدهم التسجيل في " + product + " بعنوان البريد هذا، لكن لديك حساب بالفعل.",
			},
			Footer: "إذا نسيت كلمة المرور، اطلب من مسؤول الحساب في شركتك إعادة تعيينها. وإذا لم تكن أنت من حاول التسجيل، يمكنك تجاهل هذه الرسالة.",
		}
		if signInURL != "" {
			e.LinkText, e.Link = "تسجيل الدخول", signInURL
		} else {
			e.Lines = append(e.Lines, "سجّل الدخول من صفحة الدخول المعتادة.")
		}
	} else {
		e = emailText{
			Subject:  "You already have a " + product + " account",
			Greeting: greetingEN(name),
			Lines: []string{
				"Someone tried to sign up for " + product + " with this email address, but you already have an account.",
			},
			Footer: "If you've forgotten your password, ask your company's admin to reset it. If this wasn't you, you can ignore this email.",
		}
		if signInURL != "" {
			e.LinkText, e.Link = "Sign in", signInURL
		} else {
			e.Lines = append(e.Lines, "Sign in at the usual address.")
		}
	}
	return render(lang, to, e)
}

func greetingEN(name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return "Hi " + name + ","
	}
	return "Hi,"
}

func greetingAR(name string) string {
	if name = strings.TrimSpace(name); name != "" {
		return "مرحباً " + name + "،"
	}
	return "مرحباً،"
}

func render(lang, to string, e emailText) Message {
	var text strings.Builder
	text.WriteString(e.Greeting + "\n\n")
	for _, l := range e.Lines {
		text.WriteString(l + "\n")
	}
	if e.Code != "" {
		text.WriteString("\n    " + e.Code + "\n")
	}
	if e.Link != "" {
		text.WriteString("\n" + e.LinkText + ": " + e.Link + "\n")
	}
	text.WriteString("\n" + e.Footer + "\n")

	dir := "ltr"
	if lang == "ar" {
		dir = "rtl"
	}
	var html bytes.Buffer
	_ = htmlTemplate.Execute(&html, map[string]any{"Dir": dir, "Lang": lang, "E": e})
	return Message{To: to, Subject: e.Subject, Text: text.String(), HTML: html.String()}
}

var htmlTemplate = template.Must(template.New("email").Parse(`<!doctype html>
<html lang="{{.Lang}}" dir="{{.Dir}}"><body style="margin:0;padding:24px;background:#F7F8FA;font-family:Inter,Segoe UI,Tahoma,Arial,sans-serif;color:#111827">
<div style="max-width:480px;margin:0 auto;background:#FFFFFF;border:1px solid #E5E7EB;border-radius:16px;padding:28px" dir="{{.Dir}}">
<p style="margin:0 0 16px;font-size:16px">{{.E.Greeting}}</p>
{{range .E.Lines}}<p style="margin:0 0 12px;font-size:15px;line-height:1.55;color:#374151">{{.}}</p>{{end}}
{{if .E.Code}}<p dir="ltr" style="margin:8px 0 20px;font-size:32px;font-weight:700;letter-spacing:8px;color:#047857;text-align:center">{{.E.Code}}</p>{{end}}
{{if .E.Link}}<p style="margin:8px 0 20px;text-align:center"><a href="{{.E.Link}}" style="display:inline-block;background:#047857;color:#FFFFFF;text-decoration:none;font-weight:600;padding:12px 24px;border-radius:10px">{{.E.LinkText}}</a></p>{{end}}
<p style="margin:0;font-size:13px;line-height:1.5;color:#6B7280">{{.E.Footer}}</p>
</div></body></html>`))

// Invitation carries a link to join a company. inviter and company are shown
// so the person knows who asked; days is how long the link works.
func Invitation(lang, to, inviter, company, link, product string, days int) Message {
	d := strconv.Itoa(days)
	var e emailText
	if lang == "ar" {
		e = emailText{
			Subject:  inviter + " يدعوك للانضمام إلى " + company + " في " + product,
			Greeting: "مرحباً،",
			Lines:    []string{inviter + " يدعوك للانضمام إلى فريق " + company + " في " + product + "، للرد على رسائل واتساب مع زملائك."},
			LinkText: "قبول الدعوة",
			Link:     link,
			Footer:   "الرابط صالح لمدة " + d + " أيام ويُستخدم مرة واحدة. إذا لم تكن تتوقع هذه الدعوة، يمكنك تجاهل هذه الرسالة.",
		}
	} else {
		e = emailText{
			Subject:  inviter + " invited you to " + company + " on " + product,
			Greeting: "Hello,",
			Lines:    []string{inviter + " invited you to join the " + company + " team on " + product + ", to answer WhatsApp messages together."},
			LinkText: "Accept the invitation",
			Link:     link,
			Footer:   "The link works for " + d + " days and can be used once. If you weren't expecting this, you can ignore this email.",
		}
	}
	return render(lang, to, e)
}
