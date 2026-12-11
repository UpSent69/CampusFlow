package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Quantum103/Hacss/backend/internal/config"
)

func testHTTPHandler(t *testing.T) (*Handler, *fakeRepository) {
	t.Helper()
	repo := &fakeRepository{user: UserRecord{User: User{ID: "u-1", Email: "known@example.edu", FullName: "Student", Role: RoleStudent}, PasswordHash: "hash:correct-password"}}
	service, err := NewService(repo, testHasher{})
	if err != nil {
		t.Fatal(err)
	}
	return NewHandler(service, config.SecurityConfig{AllowedOrigins: []string{"http://localhost:5173"}, SessionCookieName: "campus_session"}), repo
}

func TestLoginSetsHttpOnlyLaxSessionCookie(t *testing.T) {
	h, _ := testHTTPHandler(t)
	body := bytes.NewBufferString("{\"email\":\"known@example.edu\",\"password\":\"correct-password\"}")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.login(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one session cookie, got %d", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != "campus_session" || cookie.Value == "" || !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatalf("unexpected development cookie: %+v", cookie)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("auth response must not be cached")
	}
}

func TestLoginAcceptsIdentifierField(t *testing.T) {
	h, _ := testHTTPHandler(t)
	body := bytes.NewBufferString("{\"identifier\":\"known@example.edu\",\"password\":\"correct-password\"}")
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.login(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("identifier login should succeed, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestProductionCookieUsesHostPrefixAndSecure(t *testing.T) {
	service, err := NewService(&fakeRepository{user: UserRecord{User: User{ID: "u", Email: "known@example.edu", Role: RoleStudent}, PasswordHash: "hash:correct-password"}}, testHasher{})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(service, config.SecurityConfig{AllowedOrigins: []string{"https://campus.example.edu"}, SessionCookieName: "__Host-campus_session", SecureCookies: true})
	rec := httptest.NewRecorder()
	h.setSessionCookie(rec, "secret")
	cookie := rec.Result().Cookies()[0]
	if cookie.Name != "__Host-campus_session" || !cookie.Secure || !cookie.HttpOnly || cookie.Path != "/" || cookie.Domain != "" || cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected production cookie: %+v", cookie)
	}
}

func TestLoginUnknownAndWrongPasswordHaveSamePublicError(t *testing.T) {
	h, _ := testHTTPHandler(t)
	request := func(email string) *httptest.ResponseRecorder {
		body := bytes.NewBufferString("{\"email\":\"" + email + "\",\"password\":\"wrong-password\"}")
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:5173")
		rec := httptest.NewRecorder()
		h.login(rec, req)
		return rec
	}
	unknown, wrong := request("unknown@example.edu"), request("known@example.edu")
	if unknown.Code != http.StatusUnauthorized || wrong.Code != http.StatusUnauthorized {
		t.Fatalf("expected both 401, got %d and %d", unknown.Code, wrong.Code)
	}
	var a, b map[string]any
	if err := json.Unmarshal(unknown.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(wrong.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	codeA := a["error"].(map[string]any)["code"]
	codeB := b["error"].(map[string]any)["code"]
	if codeA != codeB || codeA != "invalid_credentials" {
		t.Fatalf("credential error mismatch: %v / %v", a, b)
	}
}

func TestLoginRejectsUnlistedAndMissingOrigin(t *testing.T) {
	for _, origin := range []string{"", "https://evil.example"} {
		h, _ := testHTTPHandler(t)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewBufferString("{\"email\":\"known@example.edu\",\"password\":\"correct-password\"}"))
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		h.login(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("origin %q: expected 403, got %d", origin, rec.Code)
		}
	}
}

func TestPublicRegistrationRejectsClientRole(t *testing.T) {
	h, _ := testHTTPHandler(t)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/register", bytes.NewBufferString("{\"fullName\":\"Student\",\"group\":\"A-1\",\"email\":\"new@example.edu\",\"password\":\"long-enough-password\",\"role\":\"admin\"}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:5173")
	rec := httptest.NewRecorder()
	h.register(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown role property must be rejected, got %d", rec.Code)
	}
}

func TestCSRFRotationInvalidatesPreviousToken(t *testing.T) {
	h, repo := testHTTPHandler(t)
	first, err := h.service.IssueCSRF(context.Background(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := h.service.ValidateCSRF(context.Background(), "session-1", first)
	if err != nil || !ok {
		t.Fatalf("first token should be valid: %v %v", ok, err)
	}
	second, err := h.service.IssueCSRF(context.Background(), "session-1")
	if err != nil {
		t.Fatal(err)
	}
	ok, err = h.service.ValidateCSRF(context.Background(), "session-1", first)
	if err != nil || ok {
		t.Fatalf("old token should be invalid: %v %v", ok, err)
	}
	ok, err = h.service.ValidateCSRF(context.Background(), "session-1", second)
	if err != nil || !ok {
		t.Fatalf("new token should be valid: %v %v", ok, err)
	}
	if len(repo.csrfHash) != sha256.Size {
		t.Fatal("only SHA-256 hash should be stored")
	}
}

func TestRequireRolesUsesPrincipalRoleFromContext(t *testing.T) {
	h, _ := testHTTPHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	principal := Principal{User: User{ID: "u", Role: RoleStudent}}
	req = req.WithContext(context.WithValue(req.Context(), principalContextKey, principal))
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	rec := httptest.NewRecorder()
	h.RequireRoles(RoleAdmin)(next).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("student should not pass admin middleware, got %d", rec.Code)
	}
}

type logoutTestRepository struct{ *fakeRepository }

func (r *logoutTestRepository) FindActiveSession(_ context.Context, _ []byte) (SessionRecord, error) {
	if r.revoked {
		return SessionRecord{}, ErrInvalidSession
	}
	return r.session, nil
}

func TestLogoutRequiresCSRFAndRevokesSession(t *testing.T) {
	for _, csrf := range []string{"", "wrong-token"} {
		base := &fakeRepository{session: SessionRecord{SessionID: "session-1", User: User{ID: "u", Role: RoleStudent}}}
		repo := &logoutTestRepository{fakeRepository: base}
		expected := sha256.Sum256([]byte("correct-csrf-token"))
		repo.csrfHash = expected[:]
		service, err := NewService(repo, testHasher{})
		if err != nil {
			t.Fatal(err)
		}
		h := NewHandler(service, config.SecurityConfig{AllowedOrigins: []string{"http://localhost:5173"}, SessionCookieName: "campus_session"})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.AddCookie(&http.Cookie{Name: "campus_session", Value: "session-token"})
		req.Header.Set("Origin", "http://localhost:5173")
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rec := httptest.NewRecorder()
		h.Authentication(h.RequireCSRF(http.HandlerFunc(h.logout))).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("csrf %q: expected 403, got %d", csrf, rec.Code)
		}
		if repo.revoked {
			t.Errorf("csrf %q: session was revoked unexpectedly", csrf)
		}
	}

	base := &fakeRepository{session: SessionRecord{SessionID: "session-2", User: User{ID: "u", Role: RoleStudent}}}
	repo := &logoutTestRepository{fakeRepository: base}
	expected := sha256.Sum256([]byte("correct-csrf-token"))
	repo.csrfHash = expected[:]
	service, err := NewService(repo, testHasher{})
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(service, config.SecurityConfig{AllowedOrigins: []string{"http://localhost:5173"}, SessionCookieName: "campus_session"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(&http.Cookie{Name: "campus_session", Value: "session-token"})
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("X-CSRF-Token", "correct-csrf-token")
	rec := httptest.NewRecorder()
	h.Authentication(h.RequireCSRF(http.HandlerFunc(h.logout))).ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || !repo.revoked {
		t.Fatalf("logout failed: status=%d revoked=%v body=%s", rec.Code, repo.revoked, rec.Body.String())
	}
	cleared := rec.Result().Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge != -1 || cleared[0].Value != "" {
		t.Fatalf("session cookie was not cleared: %+v", cleared)
	}
	if _, err := service.Authenticate(context.Background(), "session-token"); err != ErrInvalidSession {
		t.Fatalf("revoked session remained usable: %v", err)
	}
}

func TestRequireAssignedOrganization(t *testing.T) {
	h, _ := testHTTPHandler(t)
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	t.Run("rejects organizer without organization", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/organizer/events", nil)
		principal := Principal{User: User{ID: "organizer-1", Role: RoleOrganizer}}
		req = req.WithContext(context.WithValue(req.Context(), principalContextKey, principal))
		rec := httptest.NewRecorder()

		h.RequireAssignedOrganization(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden || !bytes.Contains(rec.Body.Bytes(), []byte("organization_required")) {
			t.Fatalf("unassigned organizer must receive 403 organization_required, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("allows organizer assigned by administrator", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/organizer/events", nil)
		organizationID := "organization-1"
		principal := Principal{User: User{
			ID: "organizer-1", Role: RoleOrganizer, OrganizationID: &organizationID,
		}}
		req = req.WithContext(context.WithValue(req.Context(), principalContextKey, principal))
		rec := httptest.NewRecorder()

		h.RequireAssignedOrganization(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("assigned organizer should pass organization guard, got %d", rec.Code)
		}
	})

	t.Run("rejects missing principal", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/organizer/events", nil)
		rec := httptest.NewRecorder()

		h.RequireAssignedOrganization(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("missing principal must receive 401, got %d", rec.Code)
		}
	})
}

func TestPatchMeRequiresCSRFAndUpdatesOnlyAuthenticatedStudent(t *testing.T) {
	h, repo := testHTTPHandler(t)
	repo.session = SessionRecord{
		SessionID: "session-1",
		User:      User{ID: "u-1", Email: "known@example.edu", FullName: "Student", Role: RoleStudent},
	}
	repo.profileUser = repo.session.User
	csrfHash := sha256.Sum256([]byte("valid-csrf"))
	repo.csrfHash = csrfHash[:]

	request := func(csrf, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:5173")
		req.AddCookie(&http.Cookie{Name: "campus_session", Value: "session-token"})
		if csrf != "" {
			req.Header.Set("X-CSRF-Token", csrf)
		}
		rec := httptest.NewRecorder()
		h.Authentication(h.RequireRoles(RoleStudent)(h.RequireCSRF(http.HandlerFunc(h.updateMe)))).ServeHTTP(rec, req)
		return rec
	}

	missing := request("", `{"fullName":"Updated Student","email":"updated@example.edu"}`)
	if missing.Code != http.StatusForbidden {
		t.Fatalf("PATCH without CSRF must return 403, got %d: %s", missing.Code, missing.Body.String())
	}

	updated := request("valid-csrf", `{"fullName":"Updated Student","email":"updated@example.edu"}`)
	if updated.Code != http.StatusOK {
		t.Fatalf("profile update failed: %d %s", updated.Code, updated.Body.String())
	}
	if repo.profileUser.FullName != "Updated Student" || repo.profileUser.Email != "updated@example.edu" {
		t.Fatalf("authenticated profile was not updated: %+v", repo.profileUser)
	}

	foreign := request("valid-csrf", `{"fullName":"Someone Else","email":"else@example.edu","userId":"someone-else"}`)
	if foreign.Code != http.StatusBadRequest {
		t.Fatalf("client-supplied user id must be rejected, got %d: %s", foreign.Code, foreign.Body.String())
	}
}

func TestPatchMeReturnsConflictForDuplicateEmail(t *testing.T) {
	h, repo := testHTTPHandler(t)
	repo.session = SessionRecord{SessionID: "session-1", User: repo.user.User}
	repo.profileUser = repo.user.User
	repo.profileDuplicate = true
	csrfHash := sha256.Sum256([]byte("valid-csrf"))
	repo.csrfHash = csrfHash[:]
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/auth/me", bytes.NewBufferString(`{"fullName":"Student","email":"taken@example.edu"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("X-CSRF-Token", "valid-csrf")
	req.AddCookie(&http.Cookie{Name: "campus_session", Value: "session-token"})
	rec := httptest.NewRecorder()
	h.Authentication(h.RequireRoles(RoleStudent)(h.RequireCSRF(http.HandlerFunc(h.updateMe)))).ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("duplicate email must return 409, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestLogoutAllowsSameOriginBehindTrustedTLSProxy(t *testing.T) {
	base := &fakeRepository{session: SessionRecord{
		SessionID: "session-proxy",
		User:      User{ID: "u", Role: RoleAdmin},
	}}
	repo := &logoutTestRepository{fakeRepository: base}
	expected := sha256.Sum256([]byte("correct-csrf-token"))
	repo.csrfHash = expected[:]

	service, err := NewService(repo, testHasher{})
	if err != nil {
		t.Fatal(err)
	}
	_, proxyNetwork, err := net.ParseCIDR("172.30.240.254/32")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(service, config.SecurityConfig{
		AllowedOrigins:    []string{"http://localhost:5173"},
		TrustedProxies:    []*net.IPNet{proxyNetwork},
		SessionCookieName: "campus_session",
	})

	req := httptest.NewRequest(http.MethodPost, "http://backend:8080/api/v1/auth/logout", nil)
	req.Host = "campus.example.edu"
	req.RemoteAddr = "172.30.240.254:43210"
	req.AddCookie(&http.Cookie{Name: "campus_session", Value: "session-token"})
	req.Header.Set("Origin", "https://campus.example.edu")
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-CSRF-Token", "correct-csrf-token")

	rec := httptest.NewRecorder()
	h.Authentication(h.RequireCSRF(http.HandlerFunc(h.logout))).ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent || !repo.revoked {
		t.Fatalf("same-origin logout behind trusted proxy failed: status=%d revoked=%v body=%s", rec.Code, repo.revoked, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "campus_session" ||
		cookies[0].Value != "" || cookies[0].MaxAge != -1 {
		t.Fatalf("same-origin logout did not clear the session cookie: %+v", cookies)
	}
}

func TestAuthRejectsSpoofedForwardedProtoFromUntrustedRemote(t *testing.T) {
	h, _ := testHTTPHandler(t)
	_, proxyNetwork, err := net.ParseCIDR("172.30.240.254/32")
	if err != nil {
		t.Fatal(err)
	}
	h.trustedProxies = []*net.IPNet{proxyNetwork}

	req := httptest.NewRequest(http.MethodPost, "http://backend:8080/api/v1/auth/logout", nil)
	req.Host = "campus.example.edu"
	req.RemoteAddr = "203.0.113.15:43210"
	req.Header.Set("Origin", "https://campus.example.edu")
	req.Header.Set("X-Forwarded-Proto", "https")

	if h.originAllowed(req) {
		t.Fatal("an untrusted remote must not use X-Forwarded-Proto to bypass origin validation")
	}
}
