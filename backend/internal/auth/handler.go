package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Hacss/backend/internal/config"
	"github.com/Quantum103/Hacss/backend/internal/requestsecurity"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

type Handler struct {
	service          *Service
	cookieName       string
	secureCookies    bool
	allowed          map[string]struct{}
	trustedProxies   []*net.IPNet
	clientIPProxyKey string
	limiter          *RateLimiter
}

func NewHandler(service *Service, security config.SecurityConfig) *Handler {
	allowed := make(map[string]struct{}, len(security.AllowedOrigins))
	for _, origin := range security.AllowedOrigins {
		if origin != "*" {
			allowed[origin] = struct{}{}
		}
	}
	cookieName := security.SessionCookieName
	if cookieName == "" {
		cookieName = "campus_session"
	}
	return &Handler{
		service: service, cookieName: cookieName, secureCookies: security.SecureCookies,
		allowed: allowed, trustedProxies: security.TrustedProxies,
		clientIPProxyKey: security.ClientIPProxyKey, limiter: NewRateLimiter(20000),
	}
}

func (h *Handler) MountRoutes(r chi.Router) {
	r.Post("/register", h.register)
	r.Post("/login", h.login)
	r.Post("/organizer-invites/inspect", h.inspectOrganizerInvite)
	r.Post("/organizer-invites/accept", h.acceptOrganizerInvite)
	r.Group(func(protected chi.Router) {
		protected.Use(h.Authentication)
		protected.Get("/me", h.me)
		protected.With(h.RequireRoles(RoleStudent), h.RequireCSRF).Patch("/me", h.updateMe)
		protected.Get("/csrf", h.csrf)
		protected.With(h.RequireCSRF).Post("/logout", h.logout)
	})
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r) {
		writeAuthError(w, r, http.StatusForbidden, "csrf_failed", "The request origin is not allowed.", nil)
		return
	}
	if !h.allowRequest(w, r, "register", 5, time.Hour) {
		return
	}
	var body struct {
		FullName string `json:"fullName"`
		Group    string `json:"group"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	result, err := h.service.Register(r.Context(), RegisterInput{FullName: body.FullName, Group: body.Group, Email: body.Email, Password: body.Password})
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.setSessionCookie(w, result.Token)
	writeAuthJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"user": result.User}})
}
func (h *Handler) inspectOrganizerInvite(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r) {
		writeAuthError(w, r, http.StatusForbidden, "csrf_failed", "The request origin is not allowed.", nil)
		return
	}
	if !h.allowRequest(w, r, "invite-inspect", 20, 15*time.Minute) {
		return
	}
	var body struct {
		InviteToken string `json:"inviteToken"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	preview, err := h.service.InspectOrganizerInvite(r.Context(), body.InviteToken)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]any{"data": preview})
}

func (h *Handler) acceptOrganizerInvite(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r) {
		writeAuthError(w, r, http.StatusForbidden, "csrf_failed", "The request origin is not allowed.", nil)
		return
	}
	if !h.allowRequest(w, r, "invite-accept", 5, time.Hour) {
		return
	}
	var body struct {
		InviteToken string `json:"inviteToken"`
		FullName    string `json:"fullName"`
		Email       string `json:"email"`
		Password    string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	result, err := h.service.RegisterOrganizer(r.Context(), OrganizerRegistrationInput{
		InviteToken: body.InviteToken, FullName: body.FullName, Email: body.Email, Password: body.Password,
	})
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.setSessionCookie(w, result.Token)
	writeAuthJSON(w, http.StatusCreated, map[string]any{"data": map[string]any{"user": result.User}})
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !h.originAllowed(r) {
		writeAuthError(w, r, http.StatusForbidden, "csrf_failed", "The request origin is not allowed.", nil)
		return
	}
	if !h.allowRequest(w, r, "login", 10, 15*time.Minute) {
		return
	}
	var body struct {
		Identifier string `json:"identifier"`
		Email      string `json:"email"` // Backward-compatible email field for existing clients.
		Password   string `json:"password"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Identifier) != "" && strings.TrimSpace(body.Email) != "" {
		writeAuthError(w, r, http.StatusBadRequest, "invalid_request", "Provide either identifier or email, not both.", nil)
		return
	}
	identifier := body.Identifier
	if strings.TrimSpace(identifier) == "" {
		identifier = body.Email
	}
	result, err := h.service.Login(r.Context(), LoginInput{Identifier: identifier, Password: body.Password})
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	h.setSessionCookie(w, result.Token)
	writeAuthJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"user": result.User}})
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		writeAuthError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication is required.", nil)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"user": principal.User}})
}
func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		writeAuthError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication is required.", nil)
		return
	}
	var body struct {
		FullName string `json:"fullName"`
		Email    string `json:"email"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	user, err := h.service.UpdateStudentProfile(r.Context(), principal.ID, ProfileUpdateInput{
		FullName: body.FullName,
		Email:    body.Email,
	})
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"user": user}})
}

func (h *Handler) csrf(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		writeAuthError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication is required.", nil)
		return
	}
	token, err := h.service.IssueCSRF(r.Context(), principal.SessionID)
	if errors.Is(err, ErrInvalidSession) {
		writeAuthError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication is required.", nil)
		return
	}
	if err != nil {
		writeAuthError(w, r, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.", nil)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]any{"data": map[string]string{"csrfToken": token}})
}
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	principal, ok := PrincipalFromContext(r.Context())
	if !ok {
		writeAuthError(w, r, http.StatusUnauthorized, "unauthorized", "Authentication is required.", nil)
		return
	}
	if err := h.service.RevokeSession(r.Context(), principal.SessionID); err != nil && !errors.Is(err, ErrInvalidSession) {
		writeAuthError(w, r, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.", nil)
		return
	}
	h.clearSessionCookie(w)
	setNoStore(w)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) allowRequest(w http.ResponseWriter, r *http.Request, action string, limit int, window time.Duration) bool {
	address := authenticatedClientIP(r, h.clientIPProxyKey, time.Now())
	if address == "" {
		address = remoteAddress(r, h.trustedProxies)
	}
	if h.limiter.Allow(action+":"+address, limit, window) {
		return true
	}
	w.Header().Set("Retry-After", fmt.Sprintf("%d", int(window.Seconds())))
	writeAuthError(w, r, http.StatusTooManyRequests, "rate_limited", "Too many authentication attempts. Try again later.", nil)
	return false
}

func authenticatedClientIP(r *http.Request, key string, now time.Time) string {
	if key == "" {
		return ""
	}
	address := r.Header.Get("X-CampusFlow-Client-IP")
	ip := net.ParseIP(address)
	if ip == nil {
		return ""
	}
	timestamp := r.Header.Get("X-CampusFlow-Client-Time")
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || seconds < now.Unix()-180 || seconds > now.Unix()+30 {
		return ""
	}
	signature, err := hex.DecodeString(r.Header.Get("X-CampusFlow-Client-Signature"))
	if err != nil {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(mac, timestamp+"\n"+address+"\n"+r.Method+"\n"+r.URL.EscapedPath())
	if hmac.Equal(signature, mac.Sum(nil)) {
		return ip.String()
	}
	return ""
}

func remoteAddress(r *http.Request, trusted []*net.IPNet) string {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	peerIP := net.ParseIP(peer)
	if peerIP == nil || !isTrustedProxy(peerIP, trusted) {
		return peer
	}
	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	if len(forwarded) == 1 && strings.TrimSpace(forwarded[0]) == "" {
		return peer
	}
	for i := len(forwarded) - 1; i >= 0; i-- {
		candidate := net.ParseIP(strings.TrimSpace(forwarded[i]))
		if candidate == nil {
			return peer
		}
		if !isTrustedProxy(candidate, trusted) {
			return candidate.String()
		}
	}
	return peer
}
func isTrustedProxy(ip net.IP, trusted []*net.IPNet) bool {
	for _, network := range trusted {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}
func (h *Handler) originAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if _, ok := h.allowed[origin]; ok {
		return true
	}
	return requestsecurity.IsSameOriginRequest(r, origin, h.trustedProxies)
}

func (h *Handler) setSessionCookie(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{Name: h.cookieName, Value: token, Path: "/", HttpOnly: true, Secure: h.secureCookies, SameSite: http.SameSiteLaxMode, MaxAge: int(SessionLifetime.Seconds()), Expires: time.Now().Add(SessionLifetime)})
}
func (h *Handler) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: h.cookieName, Value: "", Path: "/", HttpOnly: true, Secure: h.secureCookies, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0)})
}
func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	var validation *ValidationError
	switch {
	case errors.As(err, &validation):
		writeAuthError(w, r, http.StatusUnprocessableEntity, "validation_error", "Request validation failed.", map[string]any{"fields": validation.Fields})
	case errors.Is(err, ErrEmailAlreadyExists):
		writeAuthError(w, r, http.StatusConflict, "email_already_exists", "An account with this email already exists.", nil)
	case errors.Is(err, ErrProfileUnavailable):
		writeAuthError(w, r, http.StatusNotFound, "profile_not_found", "The student profile is unavailable.", nil)
	case errors.Is(err, ErrStudentGroupNotFound):
		writeAuthError(w, r, http.StatusUnprocessableEntity, "invalid_group", "The group does not exist or is not assigned to a curator.", map[string]any{"fields": map[string]string{"group": "Enter a group that is assigned to a curator."}})
	case errors.Is(err, ErrOrganizerInviteInvalid):
		writeAuthError(w, r, http.StatusUnprocessableEntity, "invalid_invite", "This organizer invitation is invalid, expired, already used, or revoked.", nil)
	case errors.Is(err, ErrInvalidCredentials):
		writeAuthError(w, r, http.StatusUnauthorized, "invalid_credentials", "Email or curator full name and password are incorrect.", nil)
	case errors.Is(err, ErrAmbiguousCuratorLogin):
		writeAuthError(w, r, http.StatusConflict, "ambiguous_curator_login", "More than one curator account has this full name. Contact an administrator.", nil)
	case errors.Is(err, ErrCuratorFullNameAlreadyExists):
		writeAuthError(w, r, http.StatusConflict, "curator_already_exists", "A curator with this full name already exists.", nil)
	default:
		writeAuthError(w, r, http.StatusInternalServerError, "internal_error", "An unexpected error occurred.", nil)
	}
}
func decodeJSON(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeAuthError(w, r, http.StatusBadRequest, "invalid_request", "Content-Type must be application/json.", nil)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		writeAuthError(w, r, http.StatusBadRequest, "invalid_request", "Request body must contain valid JSON with supported fields.", nil)
		return false
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		writeAuthError(w, r, http.StatusBadRequest, "invalid_request", "Request body must contain exactly one JSON value.", nil)
		return false
	}
	return true
}
func setNoStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}
func writeAuthJSON(w http.ResponseWriter, status int, value any) {
	setNoStore(w)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func writeAuthError(w http.ResponseWriter, r *http.Request, status int, code, message string, details map[string]any) {
	payload := map[string]any{"code": code, "message": message, "requestId": middleware.GetReqID(r.Context())}
	if details != nil {
		payload["details"] = details
	}
	writeAuthJSON(w, status, map[string]any{"error": payload})
}
