package registrations

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Quantum103/Hacss/backend/internal/auth"
	"github.com/Quantum103/Hacss/backend/internal/events"
	qrcode "github.com/skip2/go-qrcode"
)

const qrPath = "/api/v1/attendance/qr"

func (h *Handler) notifyRegistrationQR(r *http.Request, eventID, studentID string) {
	if h.qrNotifier == nil {
		return
	}
	token, err := h.service.QRToken(r.Context(), eventID, studentID)
	if err != nil {
		slog.ErrorContext(r.Context(), "could not create VK registration QR token", "error", err)
		return
	}
	link, err := attendanceQRURL(r, token)
	if err != nil {
		slog.ErrorContext(r.Context(), "could not create public VK registration QR URL", "error", err)
		return
	}
	png, err := qrcode.Encode(link, qrcode.Medium, 320)
	if err != nil {
		slog.ErrorContext(r.Context(), "could not render VK registration QR image", "error", err)
		return
	}
	notifier := h.qrNotifier
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
		defer cancel()
		if err := notifier.SendRegistrationQR(ctx, studentID, eventID, png); err != nil {
			slog.Error("could not deliver registration QR to linked VK account", "error", err)
		}
	}()
}

func (h *Handler) registrationQR(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	principal, _ := auth.PrincipalFromContext(r.Context())
	eventID, err := parseEventID(r)
	if err != nil {
		events.WriteError(w, r, err)
		return
	}
	token, err := h.service.QRToken(r.Context(), eventID, principal.ID)
	if err != nil {
		events.WriteError(w, r, err)
		return
	}
	link, err := attendanceQRURL(r, token)
	if err != nil {
		events.WriteError(w, r, err)
		return
	}
	png, err := qrcode.Encode(link, qrcode.Medium, 320)
	if err != nil {
		events.WriteError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(png)
}

func attendanceQRURL(r *http.Request, token string) (string, error) {
	origin := url.URL{Scheme: "http", Host: r.Host}
	if r.TLS != nil {
		origin.Scheme = "https"
	}
	override := strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL"))
	if override == "" {
		override = strings.TrimSpace(os.Getenv("CAMPUS_PUBLIC_URL"))
	}
	if override != "" {
		parsed, err := url.Parse(override)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Hostname() == "" ||
			parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
			return "", fmt.Errorf("PUBLIC_BASE_URL must be an HTTP(S) origin")
		}
		origin = *parsed
	}
	origin.Path = qrPath
	// Browsers do not send fragments in HTTP requests or include them in referrers.
	origin.Fragment = token
	return origin.String(), nil
}

const submitQR = `
const form = document.getElementById('attendance');
const token = location.hash.slice(1);
if (/^[a-f0-9]{64}$/.test(token)) {
  history.replaceState(null, '', location.pathname);
  form.elements.token.value = token;
  form.submit();
} else {
  document.getElementById('heading').textContent = 'QR-ссылка недействительна';
  document.getElementById('message').textContent = 'Откройте QR-код из действующей записи на мероприятие.';
}
`

var qrPage = template.Must(template.New("qr-page").Parse(`<!doctype html>
<html lang="ru">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Посещение мероприятия · Афиша</title>
<style>
body{background:#100e18;color:#f5f2fb;font:1rem/1.5 system-ui,sans-serif;margin:0;padding:24px}
main{max-width:38rem;margin:10vh auto;padding:24px;border:1px solid #534a67;border-radius:12px}
a{color:#d8bfff}
</style></head>
<body><main><h1 id="heading">{{.Title}}</h1><p id="message">{{.Message}}</p>
{{if .Submit}}
<form id="attendance" method="post" action="` + qrPath + `/confirm"><input type="hidden" name="token"></form>
<noscript><p>Чтобы открыть QR-ссылку, включите JavaScript в браузере.</p></noscript>
<script>` + submitQR + `</script>
{{end}}
<a href="/student/registrations?view=attendance">К моим посещениям</a></main></body></html>`))

func (h *Handler) qrLanding(w http.ResponseWriter, _ *http.Request) {
	writeQRPage(w, http.StatusOK, "Проверяем QR-код", "Отмечаем посещение мероприятия.", true)
}

func (h *Handler) markAttendanceQR(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	if err := r.ParseForm(); err != nil {
		writeQRPage(w, http.StatusBadRequest, "QR-ссылка недействительна", "Откройте QR-код из действующей записи на мероприятие.", false)
		return
	}
	marked, err := h.service.MarkAttendanceByQR(r.Context(), r.PostForm.Get("token"))
	if err != nil {
		slog.ErrorContext(r.Context(), "QR attendance failed", "error", err)
		writeQRPage(w, http.StatusInternalServerError, "Посещение пока не отмечено", "Попробуйте открыть ссылку ещё раз.", false)
		return
	}
	if !marked {
		writeQRPage(w, http.StatusNotFound, "QR-ссылка недействительна", "Запись не найдена или больше не действует.", false)
		return
	}
	writeQRPage(w, http.StatusOK, "Посещение отмечено", "После окончания мероприятия сертификат будет доступен в кабинете.", false)
}

func writeQRPage(w http.ResponseWriter, status int, title, message string, submit bool) {
	digest := sha256.Sum256([]byte(submitQR))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'sha256-"+
		base64.StdEncoding.EncodeToString(digest[:])+"'; style-src 'unsafe-inline'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	w.WriteHeader(status)
	_ = qrPage.Execute(w, struct {
		Title, Message string
		Submit         bool
	}{title, message, submit})
}
