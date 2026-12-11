package vkbot

import (
	"bytes"
	"context"
	"hash/crc32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type transport struct {
	client   *http.Client
	endpoint string
	token    string
	groupID  int64
}

type transportError struct {
	method string
	status int
	code   int
}

func (e *transportError) Error() string {
	switch {
	case e.code != 0:
		return fmt.Sprintf("%s returned VK error %d", e.method, e.code)
	case e.status != 0:
		return fmt.Sprintf("%s returned HTTP %d", e.method, e.status)
	default:
		return e.method + " did not return a valid response"
	}
}

func retryable(err error) bool {
	var failure *transportError
	if !errors.As(err, &failure) {
		return false
	}
	if failure.code != 0 {
		return failure.code == 6 || failure.code == 9 || failure.code == 10
	}
	return failure.status == 0 || failure.status == http.StatusTooManyRequests || failure.status >= 500
}

func (t *transport) call(ctx context.Context, method string, params url.Values, result any) error {
	params.Set("access_token", t.token)
	params.Set("v", "5.199")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint+method, strings.NewReader(params.Encode()))
	if err != nil {
		return &transportError{method: method}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var response struct {
		Result json.RawMessage `json:"response"`
		Error  *struct {
			Code int `json:"error_code"`
		} `json:"error"`
	}
	if err := t.decode(req, method, &response); err != nil {
		return err
	}
	if response.Error != nil {
		return &transportError{method: method, code: response.Error.Code}
	}
	if len(response.Result) == 0 || (result != nil && json.Unmarshal(response.Result, result) != nil) {
		return &transportError{method: method}
	}
	return nil
}


func (t *transport) sendPhoto(ctx context.Context, peerID int64, caption string, png []byte, deduplicationKey string) error {
	if peerID <= 0 || len(png) == 0 {
		return &transportError{method: "messages.send photo"}
	}
	var uploadServer struct {
		UploadURL string `json:"upload_url"`
	}
	if err := t.call(ctx, "photos.getMessagesUploadServer",
		url.Values{"peer_id": {strconv.FormatInt(peerID, 10)}}, &uploadServer); err != nil {
		return err
	}
	uploadURL, err := url.Parse(uploadServer.UploadURL)
	if err != nil || uploadURL.Scheme != "https" || uploadURL.Hostname() == "" || uploadURL.User != nil {
		return &transportError{method: "photos.getMessagesUploadServer"}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("photo", "campus-registration-qr.png")
	if err != nil {
		return &transportError{method: "photo upload"}
	}
	if _, err := file.Write(png); err != nil {
		return &transportError{method: "photo upload"}
	}
	if err := writer.Close(); err != nil {
		return &transportError{method: "photo upload"}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL.String(), &body)
	if err != nil {
		return &transportError{method: "photo upload"}
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := t.client.Do(request)
	if err != nil {
		return &transportError{method: "photo upload"}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return &transportError{method: "photo upload", status: response.StatusCode}
	}
	var uploaded struct {
		Photo  string `json:"photo"`
		Server int    `json:"server"`
		Hash   string `json:"hash"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&uploaded); err != nil ||
		uploaded.Photo == "" || uploaded.Server <= 0 || uploaded.Hash == "" {
		return &transportError{method: "photo upload"}
	}

	var saved []struct {
		OwnerID   int64  `json:"owner_id"`
		ID        int64  `json:"id"`
		AccessKey string `json:"access_key"`
	}
	if err := t.call(ctx, "photos.saveMessagesPhoto", url.Values{
		"photo": {uploaded.Photo},
		"server": {strconv.Itoa(uploaded.Server)},
		"hash":  {uploaded.Hash},
	}, &saved); err != nil {
		return err
	}
	if len(saved) == 0 || saved[0].OwnerID == 0 || saved[0].ID <= 0 {
		return &transportError{method: "photos.saveMessagesPhoto"}
	}
	attachment := fmt.Sprintf("photo%d_%d", saved[0].OwnerID, saved[0].ID)
	if saved[0].AccessKey != "" {
		attachment += "_" + saved[0].AccessKey
	}
	randomID := (crc32.ChecksumIEEE([]byte(deduplicationKey)) & 0x7ffffffe) + 1
	return t.call(ctx, "messages.send", url.Values{
		"peer_id":    {strconv.FormatInt(peerID, 10)},
		"message":    {caption},
		"attachment": {attachment},
		"random_id":  {strconv.FormatUint(uint64(randomID), 10)},
	}, nil)
}

func (t *transport) decode(req *http.Request, method string, target any) error {
	resp, err := t.client.Do(req)
	if err != nil {
		// Network error strings can include a Long Poll URL with its session key.
		return &transportError{method: method}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return &transportError{method: method, status: resp.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(target); err != nil {
		return &transportError{method: method}
	}
	return nil
}

type pollSession struct {
	Server string          `json:"server"`
	Key    string          `json:"key"`
	TS     json.RawMessage `json:"ts"`
}

type incomingMessage struct {
	FromID         int64  `json:"from_id"`
	PeerID         int64  `json:"peer_id"`
	ID             int64  `json:"id"`
	ConversationID int64  `json:"conversation_message_id"`
	Out            int    `json:"out"`
	Text           string `json:"text"`
	Payload        string `json:"payload"`
}

type update struct {
	ID     string `json:"event_id"`
	Type   string `json:"type"`
	Object struct {
		Message incomingMessage `json:"message"`
	} `json:"object"`
}

type pollResponse struct {
	TS      json.RawMessage `json:"ts"`
	Failed  int             `json:"failed"`
	Updates []update        `json:"updates"`
}

func (t *transport) session(ctx context.Context) (pollSession, error) {
	var session pollSession
	err := t.call(ctx, "groups.getLongPollServer", url.Values{"group_id": {strconv.FormatInt(t.groupID, 10)}}, &session)
	if err != nil {
		return session, err
	}
	server, err := url.Parse(session.Server)
	if err != nil || server.Scheme != "https" || server.Hostname() == "" || server.User != nil ||
		session.Key == "" || cursor(session.TS) == "" {
		return session, &transportError{method: "groups.getLongPollServer"}
	}
	return session, nil
}

func cursor(raw json.RawMessage) string {
	var value string
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}

func (t *transport) poll(ctx context.Context, session pollSession) (pollResponse, error) {
	var response pollResponse
	server, err := url.Parse(session.Server)
	if err != nil {
		return response, &transportError{method: "Long Poll"}
	}
	query := server.Query()
	query.Set("act", "a_check")
	query.Set("key", session.Key)
	query.Set("ts", cursor(session.TS))
	query.Set("wait", "25")
	server.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.String(), nil)
	if err != nil {
		return response, &transportError{method: "Long Poll"}
	}
	err = t.decode(req, "Long Poll", &response)
	if err == nil && response.Failed == 0 && cursor(response.TS) == "" {
		err = &transportError{method: "Long Poll"}
	}
	return response, err
}

func (b *Bot) Run(ctx context.Context) {
	var session pollSession
	for ctx.Err() == nil {
		if session.Server == "" {
			next, err := b.transport.session(ctx)
			if err != nil {
				b.retry(ctx, "VK Long Poll connection failed", err)
				continue
			}
			session = next
			b.logger.Info("VK bot connected", "group_id", b.transport.groupID)
		}
		response, err := b.transport.poll(ctx, session)
		if err != nil {
			b.retry(ctx, "VK Long Poll request failed", err)
			continue
		}
		if response.Failed == 1 && cursor(response.TS) != "" {
			session.TS = response.TS
			continue
		}
		if response.Failed != 0 {
			session = pollSession{}
			b.retry(ctx, "VK Long Poll session reset", fmt.Errorf("protocol error %d", response.Failed))
			continue
		}
		if b.process(ctx, response.Updates) {
			session.TS = response.TS
		}
	}
}

func (b *Bot) process(ctx context.Context, updates []update) bool {
	for _, update := range updates {
		if ctx.Err() != nil {
			return false
		}
		if err := b.handle(ctx, update); err != nil {
			if retryable(err) {
				b.retry(ctx, "VK response will be retried", err)
				return false
			}
			b.logger.Warn("VK rejected a response", "error", err)
		}
	}
	return true
}

func (b *Bot) retry(ctx context.Context, message string, err error) {
	if ctx.Err() != nil {
		return
	}
	b.logger.Warn(message, "error", err)
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
