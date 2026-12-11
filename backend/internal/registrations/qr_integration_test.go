package registrations_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Hacss/backend/internal/auth"
	"github.com/Quantum103/Hacss/backend/internal/config"
	"github.com/Quantum103/Hacss/backend/internal/httpserver"
	"github.com/Quantum103/Hacss/backend/internal/registrations"
	qrcode "github.com/skip2/go-qrcode"
)

func TestRegistrationQRAndCertificate(t *testing.T) {
	f := newRegistrationFixture(t)
	ctx := context.Background()
	service := newRegistrationService(t, f.pool)
	event := f.addEvent(t, f.organizerID, "Практикум & встреча", "approved", futureStart(), nil)
	anotherEvent := f.addEvent(t, f.organizerID, "Второе мероприятие", "approved", futureStart(), nil)
	registered := make(map[string]bool)
	for _, pair := range [][2]string{{event, f.studentID}, {event, f.otherStudentID}, {anotherEvent, f.studentID}} {
		if _, err := service.Register(ctx, pair[0], pair[1]); err != nil {
			t.Fatal(err)
		}
		token, err := service.QRToken(ctx, pair[0], pair[1])
		if err != nil || len(token) != 64 || registered[token] {
			t.Fatal("registration must have its own QR token")
		}
		registered[token] = true
	}
	token, err := service.QRToken(ctx, event, f.studentID)
	if err != nil {
		t.Fatal(err)
	}

	authService, err := auth.NewService(auth.NewPostgresRepository(f.pool), auth.Argon2idHasher{})
	if err != nil {
		t.Fatal(err)
	}
	handler := auth.NewHandler(authService, config.SecurityConfig{SessionCookieName: "campus_session"})
	registrationsHandler, err := registrations.NewHandler(service)
	if err != nil {
		t.Fatal(err)
	}
	router := httpserver.NewRouter(slog.New(slog.NewTextHandler(io.Discard, nil)), poolPinger{pool: f.pool}, time.Second,
		httpserver.RouterOptions{AuthHandler: handler, RegistrationsHandler: registrationsHandler})
	studentCookie, _ := createTestSession(t, f, f.studentID)
	otherCookie, _ := createTestSession(t, f, f.otherStudentID)
	request := func(method, path, cookie, token string) *httptest.ResponseRecorder {
		form := url.Values{"token": []string{token}}
		req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: "campus_session", Value: cookie})
		}
		result := httptest.NewRecorder()
		router.ServeHTTP(result, req)
		return result
	}
	t.Setenv("PUBLIC_BASE_URL", "")
	t.Setenv("CAMPUS_PUBLIC_URL", "https://campus.example.test")
	base := "/api/v1/events/" + event + "/registrations/me"
	qrPath := "/api/v1/attendance/qr"
	confirmPath := qrPath + "/confirm"
	png := request(http.MethodGet, base+"/qr.png", studentCookie, "")
	expected, err := qrcode.Encode("https://campus.example.test"+qrPath+"#"+token, qrcode.Medium, 320)
	if err != nil || png.Code != http.StatusOK || !bytes.Equal(png.Body.Bytes(), expected) || png.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("PNG didn't encode the registration URL")
	}
	if got := request(http.MethodGet, base+"/qr.png", "", ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous QR download returned %d", got.Code)
	}
	if got := request(http.MethodGet, qrPath, "", ""); got.Code != http.StatusOK {
		t.Fatalf("QR landing page returned %d", got.Code)
	}
	if got := request(http.MethodPost, confirmPath, "", strings.Repeat("0", 64)); got.Code != http.StatusNotFound {
		t.Fatalf("unknown token returned %d", got.Code)
	}
	var before *time.Time
	readAttendance := func() *time.Time {
		t.Helper()
		var marked *time.Time
		if err := f.pool.QueryRow(ctx, "SELECT qr_attended_at FROM registrations WHERE event_id=$1 AND student_id=$2", event, f.studentID).Scan(&marked); err != nil {
			t.Fatal(err)
		}
		return marked
	}
	if readAttendance() != nil {
		t.Fatal("opening the landing page or submitting an unknown token changed attendance")
	}
	for i := 0; i < 2; i++ {
		got := request(http.MethodPost, confirmPath, "", token)
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), "Посещение отмечено") {
			t.Fatalf("QR check-in returned %d", got.Code)
		}
		marked := readAttendance()
		if marked == nil || (before != nil && !before.Equal(*marked)) {
			t.Fatal("QR check-in did not preserve the first attendance timestamp")
		}
		before = marked
	}
	if got := request(http.MethodGet, base+"/certificate.svg", studentCookie, ""); got.Code != http.StatusConflict ||
		!strings.Contains(got.Body.String(), "event_not_finished") {
		t.Fatalf("unfinished event returned %d", got.Code)
	}
	past := time.Now().UTC().AddDate(0, 0, -2)
	startsAt := time.Date(past.Year(), past.Month(), past.Day(), 22, 30, 0, 0, time.UTC)
	if _, err := f.pool.Exec(ctx, "UPDATE events SET starts_at=$2, ends_at=$3 WHERE id=$1", event, startsAt, startsAt.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := service.MarkAttended(ctx, event, f.otherStudentID); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodGet, base+"/certificate.svg", otherCookie, ""); got.Code != http.StatusConflict ||
		!strings.Contains(got.Body.String(), "qr_attendance_required") {
		t.Fatalf("attendance without QR returned %d", got.Code)
	}
	cert := request(http.MethodGet, base+"/certificate.svg", studentCookie, "")
	repeat := request(http.MethodGet, base+"/certificate.svg", studentCookie, "")
	if cert.Code != http.StatusOK || !strings.HasPrefix(cert.Header().Get("Content-Disposition"), "attachment") ||
		!bytes.Equal(cert.Body.Bytes(), repeat.Body.Bytes()) {
		t.Fatalf("certificate download returned %d or changed on retry", cert.Code)
	}
	var svg struct{ XMLName xml.Name }
	if err := xml.Unmarshal(cert.Body.Bytes(), &svg); err != nil || svg.XMLName.Local != "svg" {
		t.Fatal("certificate was not valid SVG")
	}
	for _, content := range []string{"Student One", "Практикум &amp; встреча", startsAt.AddDate(0, 0, 1).Format("02.01.2006")} {
		if !strings.Contains(cert.Body.String(), content) {
			t.Fatalf("certificate is missing %q", content)
		}
	}
	if _, err := f.pool.Exec(ctx, "UPDATE registrations SET status='cancelled',cancelled_at=clock_timestamp() WHERE event_id=$1 AND student_id=$2", event, f.studentID); err != nil {
		t.Fatal(err)
	}
	if got := request(http.MethodPost, confirmPath, "", token); got.Code != http.StatusNotFound {
		t.Fatalf("cancelled registration token returned %d", got.Code)
	}
}
