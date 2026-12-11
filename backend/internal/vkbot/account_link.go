package vkbot

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/Quantum103/Hacss/backend/internal/auth"
	"github.com/Quantum103/Hacss/backend/internal/events"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/skip2/go-qrcode"
)

const (
	vkLinkLifetime = 15 * time.Minute
	vkCodePrefix   = "CAMPUS-"
)

var (
	vkScreenNamePattern = regexp.MustCompile(`^[A-Za-z0-9._]{2,64}$`)
	vkLinkWords         = []string{
		"БЕРЁЗА", "ВОЛНА", "ГРАНИТ", "ЗВЕЗДА", "КЕДР", "КОМЕТА",
		"ЛАВАНДА", "ЛИРА", "МЕТЕОР", "ОБЛАКО", "ОРБИТА", "РАДУГА",
		"СИРЕНЬ", "СОСНА", "ФАКЕЛ", "ЯНТАРЬ",
	}
)

type vkAccountStatus struct {
	Linked             bool       `json:"linked"`
	ProfileURL         string     `json:"profileUrl,omitempty"`
	Pending            bool       `json:"pending"`
	PendingProfileURL  string     `json:"pendingProfileUrl,omitempty"`
	PendingExpiresAt   *time.Time `json:"pendingExpiresAt,omitempty"`
}

type vkAccountStartRequest struct {
	ProfileURL string `json:"profileUrl"`
}

type vkAccountStartResponse struct {
	ProfileURL       string    `json:"profileUrl"`
	VerificationWord string    `json:"verificationWord"`
	ExpiresAt        time.Time `json:"expiresAt"`
}

type vkAccountPending struct {
	ID         string
	UserID     string
	VKUserID   int64
	ProfileURL string
	ExpiresAt  time.Time
}

func (b *Bot) MountRoutes(r chi.Router, authHandler *auth.Handler) {
	if authHandler == nil || b.pool == nil || b.transport == nil || b.transport.token == "" {
		return
	}
	r.Group(func(student chi.Router) {
		student.Use(authHandler.Authentication)
		student.Use(authHandler.RequireRoles(auth.RoleStudent))
		student.Get("/me/vk-account", b.getVKAccount)
		student.Post("/me/vk-account", authHandler.RequireCSRF(http.HandlerFunc(b.startVKAccountLink)).ServeHTTP)
		student.Delete("/me/vk-account", authHandler.RequireCSRF(http.HandlerFunc(b.unlinkVKAccount)).ServeHTTP)
	})
}

func (b *Bot) getVKAccount(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		events.WriteError(w, r, events.NewAPIError(http.StatusUnauthorized, "unauthorized", "Требуется авторизация.", nil))
		return
	}
	status := vkAccountStatus{}
	err := b.pool.QueryRow(r.Context(), `SELECT profile_url
		FROM vk_account_links
		WHERE user_id=$1 AND confirmed_at IS NOT NULL
		ORDER BY confirmed_at DESC LIMIT 1`, principal.ID).Scan(&status.ProfileURL)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		events.WriteError(w, r, fmt.Errorf("load verified VK account: %w", err))
		return
	}
	status.Linked = status.ProfileURL != ""

	var pendingExpires time.Time
	err = b.pool.QueryRow(r.Context(), `SELECT profile_url, verification_expires_at
		FROM vk_account_links
		WHERE user_id=$1 AND confirmed_at IS NULL
		ORDER BY created_at DESC LIMIT 1`, principal.ID).Scan(&status.PendingProfileURL, &pendingExpires)
	if err == nil && pendingExpires.After(time.Now()) {
		status.Pending = true
		status.PendingExpiresAt = &pendingExpires
	} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		events.WriteError(w, r, fmt.Errorf("load pending VK account verification: %w", err))
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	events.WriteJSON(w, http.StatusOK, map[string]any{"data": status})
}

func (b *Bot) startVKAccountLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		events.WriteError(w, r, events.NewAPIError(http.StatusUnauthorized, "unauthorized", "Требуется авторизация.", nil))
		return
	}
	var body vkAccountStartRequest
	if err := events.DecodeJSON(w, r, &body); err != nil {
		events.WriteError(w, r, err)
		return
	}
	screenName, profileURL, err := normalizeVKProfileURL(body.ProfileURL)
	if err != nil {
		events.WriteError(w, r, events.NewAPIError(http.StatusBadRequest, "invalid_vk_profile", "Укажите публичную ссылку на личный профиль ВКонтакте, например https://vk.com/id123456.", nil))
		return
	}
	resolveCtx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	vkUserID, err := b.resolveVKUserID(resolveCtx, screenName)
	if err != nil {
		events.WriteError(w, r, events.NewAPIError(http.StatusBadGateway, "vk_profile_unavailable", "Не удалось проверить эту страницу ВКонтакте. Проверьте ссылку и доступность профиля.", nil))
		return
	}
	code, err := newVKVerificationWord()
	if err != nil {
		events.WriteError(w, r, fmt.Errorf("generate VK verification word: %w", err))
		return
	}
	digest := sha256.Sum256([]byte(code))
	expiresAt := time.Now().UTC().Add(vkLinkLifetime)

	tx, err := b.pool.Begin(r.Context())
	if err != nil {
		events.WriteError(w, r, fmt.Errorf("begin VK account linking: %w", err))
		return
	}
	defer func() { _ = tx.Rollback(r.Context()) }()

	var alreadyLinked bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS (
		SELECT 1 FROM vk_account_links
		WHERE vk_user_id=$1 AND confirmed_at IS NOT NULL AND user_id<>$2
	)`, vkUserID, principal.ID).Scan(&alreadyLinked); err != nil {
		events.WriteError(w, r, fmt.Errorf("check VK account ownership: %w", err))
		return
	}
	if alreadyLinked {
		events.WriteError(w, r, events.NewAPIError(http.StatusConflict, "vk_account_already_linked", "Этот VK-аккаунт уже привязан к другой учётной записи CAMPUS.", nil))
		return
	}

	if _, err := tx.Exec(r.Context(), "DELETE FROM vk_account_links WHERE user_id=$1 AND confirmed_at IS NULL", principal.ID); err != nil {
		events.WriteError(w, r, fmt.Errorf("replace pending VK verification: %w", err))
		return
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO vk_account_links
		(user_id,vk_user_id,profile_url,verification_hash,verification_expires_at)
		VALUES ($1,$2,$3,$4,$5)`, principal.ID, vkUserID, profileURL, digest[:], expiresAt)
	if err != nil {
		events.WriteError(w, r, fmt.Errorf("create VK account verification: %w", err))
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		events.WriteError(w, r, fmt.Errorf("commit VK account verification: %w", err))
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	events.WriteJSON(w, http.StatusCreated, map[string]any{"data": vkAccountStartResponse{
		ProfileURL: profileURL, VerificationWord: code, ExpiresAt: expiresAt,
	}})
}

func (b *Bot) unlinkVKAccount(w http.ResponseWriter, r *http.Request) {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		events.WriteError(w, r, events.NewAPIError(http.StatusUnauthorized, "unauthorized", "Требуется авторизация.", nil))
		return
	}
	if _, err := b.pool.Exec(r.Context(), "DELETE FROM vk_account_links WHERE user_id=$1", principal.ID); err != nil {
		events.WriteError(w, r, fmt.Errorf("unlink VK account: %w", err))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	events.WriteJSON(w, http.StatusOK, map[string]any{"data": map[string]bool{"unlinked": true}})
}

func normalizeVKProfileURL(raw string) (string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 512 {
		return "", "", fmt.Errorf("empty or oversized VK profile URL")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
		parsed.User != nil || parsed.Opaque != "" || parsed.Fragment != "" ||
		(parsed.Port() != "" && parsed.Port() != "443" && parsed.Port() != "80") {
		return "", "", fmt.Errorf("invalid VK profile URL")
	}
	host := strings.ToLower(parsed.Hostname())
	if host != "vk.com" && host != "www.vk.com" && host != "m.vk.com" {
		return "", "", fmt.Errorf("VK profile must be hosted on vk.com")
	}
	path, err := url.PathUnescape(strings.Trim(parsed.EscapedPath(), "/"))
	if err != nil || strings.Contains(path, "/") {
		return "", "", fmt.Errorf("invalid VK profile path")
	}
	path = strings.TrimPrefix(path, "@")
	if !vkScreenNamePattern.MatchString(path) {
		return "", "", fmt.Errorf("invalid VK screen name")
	}
	canonical := "https://vk.com/" + url.PathEscape(path)
	return path, canonical, nil
}

func (b *Bot) resolveVKUserID(ctx context.Context, screenName string) (int64, error) {
	var users []struct {
		ID int64 `json:"id"`
	}
	if err := b.transport.call(ctx, "users.get", url.Values{"user_ids": {screenName}}, &users); err != nil {
		return 0, err
	}
	if len(users) != 1 || users[0].ID <= 0 {
		return 0, fmt.Errorf("VK users.get did not return one user")
	}
	return users[0].ID, nil
}

func newVKVerificationWord() (string, error) {
	wordIndex, err := rand.Int(rand.Reader, big.NewInt(int64(len(vkLinkWords))))
	if err != nil {
		return "", err
	}
	number, err := rand.Int(rand.Reader, big.NewInt(10_000_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s%s-%010d", vkCodePrefix, vkLinkWords[wordIndex.Int64()], number.Int64()), nil
}

func (b *Bot) confirmVKAccountMessage(ctx context.Context, message incomingMessage) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(message.Text))
	if !strings.HasPrefix(code, vkCodePrefix) {
		return "", false
	}
	if b.pool == nil {
		return "Привязка ВКонтакте временно недоступна.", true
	}
	digest := sha256.Sum256([]byte(code))
	tx, err := b.pool.Begin(ctx)
	if err != nil {
		b.logger.Error("VK account confirmation could not start a transaction", "error", err)
		return "Не удалось подтвердить аккаунт сейчас. Отправьте проверочное слово ещё раз.", true
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var pending vkAccountPending
	err = tx.QueryRow(ctx, `SELECT id::text,user_id::text,vk_user_id,profile_url,verification_expires_at
		FROM vk_account_links
		WHERE verification_hash=$1 AND confirmed_at IS NULL
		FOR UPDATE`, digest[:]).Scan(&pending.ID, &pending.UserID, &pending.VKUserID, &pending.ProfileURL, &pending.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "Проверочное слово не найдено или срок его действия истёк. Создайте новое слово в профиле CAMPUS.", true
	}
	if err != nil {
		b.logger.Error("VK account confirmation lookup failed", "error", err)
		return "Не удалось проверить слово сейчас. Попробуйте ещё раз.", true
	}
	if pending.ExpiresAt.Before(time.Now()) {
		_, _ = tx.Exec(ctx, "DELETE FROM vk_account_links WHERE id=$1", pending.ID)
		_ = tx.Commit(ctx)
		return "Срок действия слова истёк. Создайте новое слово в профиле CAMPUS.", true
	}
	if pending.VKUserID != message.FromID {
		return "Это слово создано для другого VK-профиля. Отправьте его из аккаунта, ссылку на который указали в CAMPUS.", true
	}
	var linkedElsewhere bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1 FROM vk_account_links
		WHERE vk_user_id=$1 AND confirmed_at IS NOT NULL AND user_id<>$2
	)`, pending.VKUserID, pending.UserID).Scan(&linkedElsewhere); err != nil {
		b.logger.Error("VK account ownership check failed", "error", err)
		return "Не удалось проверить привязку сейчас. Попробуйте ещё раз.", true
	}
	if linkedElsewhere {
		_, _ = tx.Exec(ctx, "DELETE FROM vk_account_links WHERE id=$1", pending.ID)
		_ = tx.Commit(ctx)
		return "Этот VK-аккаунт уже привязан к другой учётной записи CAMPUS.", true
	}
	if _, err := tx.Exec(ctx, "DELETE FROM vk_account_links WHERE user_id=$1 AND confirmed_at IS NOT NULL", pending.UserID); err != nil {
		b.logger.Error("Old VK account link could not be replaced", "error", err)
		return "Не удалось обновить привязку. Попробуйте ещё раз.", true
	}
	if _, err := tx.Exec(ctx, `UPDATE vk_account_links
		SET confirmed_at=clock_timestamp(),verification_hash=NULL
		WHERE id=$1 AND confirmed_at IS NULL`, pending.ID); err != nil {
		b.logger.Error("VK account link could not be confirmed", "error", err)
		return "Не удалось сохранить подтверждение. Попробуйте ещё раз.", true
	}
	if err := tx.Commit(ctx); err != nil {
		b.logger.Error("VK account link confirmation commit failed", "error", err)
		return "Не удалось сохранить подтверждение. Попробуйте ещё раз.", true
	}

	sent, failed := b.sendExistingRegistrationQRCodes(ctx, pending.UserID, message.FromID)
	if failed > 0 {
		return fmt.Sprintf("VK-аккаунт подтверждён и привязан к CAMPUS. Отправлено QR-кодов: %d. Ещё %d не удалось отправить; попробуйте позже.", sent, failed), true
	}
	if sent == 0 {
		return "VK-аккаунт подтверждён и привязан к CAMPUS. QR-коды новых регистраций будут приходить сюда.", true
	}
	return fmt.Sprintf("VK-аккаунт подтверждён и привязан к CAMPUS. Отправил ваши активные QR-коды: %d.", sent), true
}

func (b *Bot) sendExistingRegistrationQRCodes(ctx context.Context, studentID string, peerID int64) (sent, failed int) {
	if b.pool == nil {
		return 0, 0
	}
	rows, err := b.pool.Query(ctx, `SELECT e.title,e.starts_at,r.qr_token
		FROM registrations r JOIN events e ON e.id=r.event_id
		WHERE r.student_id=$1 AND r.status='active'
		ORDER BY e.starts_at,r.id`, studentID)
	if err != nil {
		b.logger.Error("Could not load active registrations for VK QR delivery", "error", err)
		return 0, 1
	}
	defer rows.Close()
	type qrRow struct {
		title string
		start time.Time
		token string
	}
	items := make([]qrRow, 0)
	for rows.Next() {
		var item qrRow
		if err := rows.Scan(&item.title, &item.start, &item.token); err != nil {
			b.logger.Error("Could not read registration for VK QR delivery", "error", err)
			return sent, failed + 1
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		b.logger.Error("Could not iterate registrations for VK QR delivery", "error", err)
		return sent, failed + 1
	}
	for i, item := range items {
		png, err := b.registrationQRPNG(item.token)
		if err != nil {
			b.logger.Error("Could not create registration QR for VK delivery", "error", err)
			failed++
			continue
		}
		caption := fmt.Sprintf("QR-код посещения\n%s\n%s МСК", item.title, item.start.In(time.FixedZone("MSK", 3*60*60)).Format("02.01.2006 15:04"))
		if err := b.transport.sendPhoto(ctx, peerID, caption, png, fmt.Sprintf("link:%s:%d", studentID, i)); err != nil {
			b.logger.Warn("Could not send existing registration QR to VK", "error", err)
			failed++
			continue
		}
		sent++
	}
	return sent, failed
}

func (b *Bot) registrationQRPNG(token string) ([]byte, error) {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(b.publicURL), "/")
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
		parsed.Hostname() == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") ||
		parsed.RawQuery != "" || parsed.Fragment != "" || len(token) != 64 {
		return nil, fmt.Errorf("PUBLIC_BASE_URL or CAMPUS_PUBLIC_URL must be a valid site origin")
	}
	parsed.Path = "/api/v1/attendance/qr"
	parsed.Fragment = token
	return qrcode.Encode(parsed.String(), qrcode.Medium, 320)
}

func (b *Bot) SendRegistrationQR(ctx context.Context, studentID, eventID string, png []byte) error {
	if b.pool == nil {
		return nil
	}
	var peerID int64
	var title string
	var startsAt time.Time
	err := b.pool.QueryRow(ctx, `SELECT l.vk_user_id,e.title,e.starts_at
		FROM vk_account_links l
		JOIN registrations r ON r.student_id=l.user_id AND r.event_id=$2 AND r.status='active'
		JOIN events e ON e.id=r.event_id
		WHERE l.user_id=$1 AND l.confirmed_at IS NOT NULL
		ORDER BY l.confirmed_at DESC LIMIT 1`, studentID, eventID).Scan(&peerID, &title, &startsAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load linked VK recipient for registration QR: %w", err)
	}
	caption := fmt.Sprintf("QR-код посещения\n%s\n%s МСК", title, startsAt.In(time.FixedZone("MSK", 3*60*60)).Format("02.01.2006 15:04"))
	return b.transport.sendPhoto(ctx, peerID, caption, png, "registration:"+studentID+":"+eventID)
}

