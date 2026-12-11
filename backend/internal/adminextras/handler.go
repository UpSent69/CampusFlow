package adminextras

import (
	"fmt"
	"net/http"

	"github.com/Quantum103/Hacss/backend/internal/auth"
	"github.com/Quantum103/Hacss/backend/internal/events"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	pool *pgxpool.Pool
}

func NewHandler(pool *pgxpool.Pool) (*Handler, error) {
	if pool == nil {
		return nil, fmt.Errorf("admin extras PostgreSQL pool is required")
	}
	return &Handler{pool: pool}, nil
}

func (h *Handler) MountRoutes(r chi.Router, authHandler *auth.Handler) {
	if authHandler == nil {
		return
	}
	r.Group(func(reviews chi.Router) {
		reviews.Use(authHandler.Authentication)
		reviews.Use(authHandler.RequireRoles(auth.RoleAdmin, auth.RoleOrganizer))
		reviews.Get("/events/{eventID}/review-report", h.qwenReviews)
		reviews.Post("/events/{eventID}/review-report", authHandler.RequireCSRF(http.HandlerFunc(h.qwenReviews)).ServeHTTP)
	})
	r.Group(func(admin chi.Router) {
		admin.Use(authHandler.Authentication)
		admin.Use(authHandler.RequireRoles(auth.RoleAdmin))
		admin.Post("/admin/reviews/report",
			authHandler.RequireCSRF(http.HandlerFunc(h.qwenAllReviews)).ServeHTTP)
		admin.Put("/admin/events/{eventID}/registrations/{registrationID}/attendance",
			authHandler.RequireCSRF(http.HandlerFunc(h.updateAttendance)).ServeHTTP)
		admin.Post("/admin/ai/recommendations",
			authHandler.RequireCSRF(http.HandlerFunc(h.createRecommendations)).ServeHTTP)
	})
}

func writeData(w http.ResponseWriter, status int, value any) {
	events.WriteJSON(w, status, map[string]any{"data": value})
}
