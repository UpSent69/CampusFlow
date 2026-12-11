// Package vkbot serves the CampusFlow catalog through VK Bots Long Poll.
// The menu and pagination follow the AFISHA bot from AU1GU7ST/afisha.fec.
package vkbot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quantum103/Hacss/backend/internal/config"
	"github.com/Quantum103/Hacss/backend/internal/events"
	"github.com/jackc/pgx/v5/pgxpool"
)

const pageSize = 4 // VK inline keyboards allow six rows, including pagination and navigation.

type Catalog interface {
	ListPublic(ctx context.Context, filter events.Filter) ([]events.Event, int, error)
	GetPublic(ctx context.Context, eventID string) (events.Event, error)
}

type Bot struct {
	catalog   Catalog
	transport *transport
	logger    *slog.Logger
	publicURL string
	pool      *pgxpool.Pool
}

func New(cfg config.VKConfig, catalog Catalog, logger *slog.Logger, pools ...*pgxpool.Pool) *Bot {
	bot := &Bot{
		catalog: catalog, logger: logger, publicURL: cfg.PublicURL,
		transport: &transport{token: cfg.Token, groupID: cfg.GroupID, endpoint: "https://api.vk.com/method/",
			client: &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			}}},
	}
	if len(pools) > 0 {
		bot.pool = pools[0]
	}
	return bot
}

type command struct {
	Action string `json:"action"`
	ID     string `json:"id,omitempty"`
	Scope  string `json:"scope,omitempty"`
	Page   int    `json:"page,omitempty"`
}

type button struct {
	Action struct {
		Type    string `json:"type"`
		Label   string `json:"label"`
		Payload string `json:"payload"`
	} `json:"action"`
	Color string `json:"color"`
}

func newButton(label string, cmd command) button {
	payload, _ := json.Marshal(cmd)
	var result button
	result.Action.Type = "text"
	result.Action.Label = truncate(label, 40)
	result.Action.Payload = string(payload)
	result.Color = "secondary"
	return result
}

func (b *Bot) reply(ctx context.Context, incoming incomingMessage) (string, [][]button) {
	navigation := []button{
		newButton("Ближайшие", command{Action: "list"}),
		newButton("Прошедшие", command{Action: "list", Scope: "past"}),
	}
	menu := [][]button{navigation}
	var cmd command
	if incoming.Payload != "" && json.Unmarshal([]byte(incoming.Payload), &cmd) != nil {
		return "Команда не распознана. Выберите раздел афиши.", menu
	}
	queryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if cmd.Action == "event" {
		if !events.IsUUID(cmd.ID) {
			return "Мероприятие не найдено.", menu
		}
		event, err := b.catalog.GetPublic(queryCtx, cmd.ID)
		var apiErr *events.APIError
		switch {
		case errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound:
			return "Мероприятие больше не доступно.", menu
		case err != nil:
			return b.catalogUnavailable(err), menu
		}
		text := formatEvent(event) + "\n\n" + truncate(event.Description, 2400)
		if b.publicURL != "" {
			text += "\n\n" + b.publicURL + "/events/" + event.ID
		}
		return text, menu
	}

	scope, order := "upcoming", "asc"
	if cmd.Scope == "past" || strings.EqualFold(strings.TrimSpace(incoming.Text), "Прошедшие") {
		scope, order = "past", "desc"
	}
	page := cmd.Page
	if page < 1 || page > 10000 {
		page = 1
	}
	items, total, err := b.catalog.ListPublic(queryCtx, events.Filter{
		Scope: scope, Page: page, PageSize: pageSize, Sort: "startsAt", Order: order,
	})
	if err != nil {
		return b.catalogUnavailable(err), menu
	}
	var lines []string
	var rows [][]button
	for _, event := range items {
		lines = append(lines, formatEvent(event))
		rows = append(rows, []button{newButton(event.Title, command{Action: "event", ID: event.ID})})
	}
	var pagination []button
	if page > 1 {
		pagination = append(pagination, newButton("Назад", command{Action: "list", Scope: scope, Page: page - 1}))
	}
	if page*pageSize < total && page < 10000 {
		pagination = append(pagination, newButton("Далее", command{Action: "list", Scope: scope, Page: page + 1}))
	}
	if len(pagination) > 0 {
		rows = append(rows, pagination)
	}
	if len(items) == 0 {
		return "В этом разделе пока нет мероприятий.", append(rows, navigation)
	}
	return strings.Join(lines, "\n\n"), append(rows, navigation)
}

func (b *Bot) catalogUnavailable(err error) string {
	b.logger.Error("VK catalog query failed", "error", err)
	return "Афиша временно недоступна. Попробуйте ещё раз позже."
}

func truncate(value string, length int) string {
	if utf8.RuneCountInString(value) <= length {
		return value
	}
	return string([]rune(value)[:length-1]) + "…"
}

func formatEvent(event events.Event) string {
	return fmt.Sprintf("%s\n%s МСК · %s", event.Title,
		event.StartsAt.In(time.FixedZone("MSK", 3*60*60)).Format("02.01.2006 15:04"), event.Location)
}

func (b *Bot) handle(ctx context.Context, update update) error {
	message := update.Object.Message
	if update.Type != "message_new" || message.FromID <= 0 || message.PeerID != message.FromID || message.Out != 0 {
		return nil
	}
	text, handled := b.confirmVKAccountMessage(ctx, message)
	var buttons [][]button
	if !handled {
		text, buttons = b.reply(ctx, message)
	} else {
		buttons = [][]button{{
			newButton("Ближайшие", command{Action: "list"}),
			newButton("Прошедшие", command{Action: "list", Scope: "past"}),
		}}
	}
	keyboard, err := json.Marshal(struct {
		Inline  bool       `json:"inline"`
		Buttons [][]button `json:"buttons"`
	}{Inline: true, Buttons: buttons})
	if err != nil {
		return err
	}
	// A repeated delivery uses the same random_id so VK can deduplicate the response.
	key := fmt.Sprintf("%d:%s:%d:%d:%d", b.transport.groupID, update.ID, message.PeerID, message.ID, message.ConversationID)
	randomID := (crc32.ChecksumIEEE([]byte(key)) & 0x7ffffffe) + 1
	return b.transport.call(ctx, "messages.send", url.Values{
		"peer_id": {strconv.FormatInt(message.PeerID, 10)}, "message": {text},
		"keyboard": {string(keyboard)}, "random_id": {strconv.FormatUint(uint64(randomID), 10)},
	}, nil)
}
