package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var telegramMethod = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,63}$`)

// telegramAPI deliberately keeps the token in the HTTPS request path only. It
// never includes request URLs, response bodies, or Telegram error text in an
// error returned to callers or written to logs.
type telegramAPI struct {
	token  string
	base   string
	client *http.Client
}

type telegramRateLimitError struct{ RetryAfter time.Duration }

func (e *telegramRateLimitError) Error() string { return "Telegram requested a retry delay" }

func newTelegramAPI(token string) *telegramAPI {
	return &telegramAPI{token: token, base: "https://api.telegram.org", client: &http.Client{Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (api *telegramAPI) call(ctx context.Context, method string, input, output any) error {
	if api == nil || api.token == "" || !telegramMethod.MatchString(method) {
		return errors.New("Telegram API is not configured")
	}
	body, err := json.Marshal(input)
	if err != nil {
		return errors.New("Telegram request could not be encoded")
	}
	endpoint := strings.TrimRight(api.base, "/") + "/bot" + api.token + "/" + method
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("Telegram request could not be created")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := api.client.Do(req)
	if err != nil {
		return errors.New("Telegram service unavailable")
	}
	defer resp.Body.Close()
	limited := io.LimitReader(resp.Body, 1<<20)
	var envelope struct {
		OK         bool            `json:"ok"`
		Result     json.RawMessage `json:"result"`
		ErrorCode  int             `json:"error_code"`
		Parameters struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.NewDecoder(limited).Decode(&envelope) != nil {
		return fmt.Errorf("Telegram %s response was invalid", method)
	}
	if resp.StatusCode == http.StatusTooManyRequests || envelope.ErrorCode == http.StatusTooManyRequests {
		delay := envelope.Parameters.RetryAfter
		if delay < 1 {
			delay = 1
		}
		if delay > 3600 {
			delay = 3600
		}
		return &telegramRateLimitError{RetryAfter: time.Duration(delay) * time.Second}
	}
	if resp.StatusCode != http.StatusOK || !envelope.OK {
		return fmt.Errorf("Telegram %s request failed", method)
	}
	if output != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, output); err != nil {
			return fmt.Errorf("Telegram %s response was invalid", method)
		}
	}
	return nil
}

func (api *telegramAPI) sendText(ctx context.Context, chat int64, text string, markup *telegramMarkup) error {
	if chat <= 0 || len(text) == 0 || len(text) > 4096 {
		return errInvalid
	}
	return api.call(ctx, "sendMessage", map[string]any{"chat_id": chat, "text": text, "reply_markup": markup}, nil)
}

func (api *telegramAPI) answerCallback(ctx context.Context, id, text string) error {
	if id == "" || len(id) > 256 {
		return errInvalid
	}
	return api.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}

func (api *telegramAPI) sendPhotoFile(ctx context.Context, chat int64, fileID, caption string, markup *telegramMarkup) error {
	return api.sendMediaFile(ctx, "sendPhoto", "photo", chat, fileID, caption, markup)
}

func (api *telegramAPI) sendMediaFile(ctx context.Context, method, field string, chat int64, fileID, caption string, markup *telegramMarkup) error {
	if chat <= 0 || fileID == "" || len(caption) > 1024 {
		return errInvalid
	}
	fields := map[string]string{"sendPhoto": "photo", "sendDocument": "document", "sendVideo": "video", "sendVoice": "voice"}
	if fields[method] != field {
		return errInvalid
	}
	return api.call(ctx, method, map[string]any{"chat_id": chat, field: fileID, "caption": caption, "reply_markup": markup}, nil)
}

func (api *telegramAPI) sendPhotoBytes(ctx context.Context, chat int64, image []byte, caption string) error {
	if api == nil || api.token == "" || chat <= 0 || len(image) == 0 || len(image) > 8<<20 || len(caption) > 1024 {
		return errInvalid
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("chat_id", strconv.FormatInt(chat, 10))
	_ = writer.WriteField("caption", caption)
	part, err := writer.CreateFormFile("photo", "payment-qr.png")
	if err != nil {
		return err
	}
	if _, err = part.Write(image); err != nil {
		return err
	}
	if err = writer.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(api.base, "/")+"/bot"+api.token+"/sendPhoto", &body)
	if err != nil {
		return errors.New("Telegram request could not be created")
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := api.client.Do(req)
	if err != nil {
		return errors.New("Telegram service unavailable")
	}
	defer resp.Body.Close()
	var envelope struct {
		OK bool `json:"ok"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&envelope) != nil || !envelope.OK {
		return errors.New("Telegram sendPhoto request failed")
	}
	return nil
}

type telegramUpdate struct {
	ID       int64             `json:"update_id"`
	Message  *telegramMessage  `json:"message,omitempty"`
	Callback *telegramCallback `json:"callback_query,omitempty"`
}
type telegramUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}
type telegramFile struct {
	ID   string `json:"file_id"`
	Name string `json:"file_name"`
	Size int64  `json:"file_size"`
}
type telegramMessage struct {
	ID   int64 `json:"message_id"`
	Chat struct {
		ID   int64  `json:"id"`
		Type string `json:"type"`
	} `json:"chat"`
	From     *telegramUser  `json:"from,omitempty"`
	Text     string         `json:"text,omitempty"`
	Caption  string         `json:"caption,omitempty"`
	Photo    []telegramFile `json:"photo,omitempty"`
	Document *telegramFile  `json:"document,omitempty"`
	Video    *telegramFile  `json:"video,omitempty"`
	Voice    *telegramFile  `json:"voice,omitempty"`
}
type telegramCallback struct {
	ID      string           `json:"id"`
	From    telegramUser     `json:"from"`
	Data    string           `json:"data"`
	Message *telegramMessage `json:"message,omitempty"`
}
type telegramButton struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
}
type telegramWebApp struct {
	URL string `json:"url"`
}
type telegramMarkup struct {
	Inline    [][]telegramButton   `json:"-"`
	WebAppURL string               `json:"-"`
	Copies    []telegramCopyButton `json:"-"`
}

type telegramCopyButton struct {
	Label string
	Value string
}

func (m telegramMarkup) MarshalJSON() ([]byte, error) {
	type buttonJSON struct {
		Text     string          `json:"text"`
		Callback string          `json:"callback_data,omitempty"`
		WebApp   *telegramWebApp `json:"web_app,omitempty"`
		Copy     *struct {
			Text string `json:"text"`
		} `json:"copy_text,omitempty"`
	}
	rows := make([][]buttonJSON, 0, len(m.Inline))
	for _, row := range m.Inline {
		converted := make([]buttonJSON, 0, len(row))
		for _, item := range row {
			value := buttonJSON{Text: item.Text, Callback: item.Data}
			if item.Data == "" && m.WebAppURL != "" {
				value.WebApp = &telegramWebApp{URL: m.WebAppURL}
			}
			converted = append(converted, value)
		}
		rows = append(rows, converted)
	}
	if len(m.Copies) > 0 {
		row := []buttonJSON{}
		for _, item := range m.Copies {
			if item.Value == "" || len([]rune(item.Value)) > 256 || strings.ContainsAny(item.Value, "\r\n\x00") {
				continue
			}
			value := buttonJSON{Text: item.Label}
			value.Copy = &struct {
				Text string `json:"text"`
			}{Text: item.Value}
			row = append(row, value)
		}
		if len(row) > 0 {
			rows = append([][]buttonJSON{row}, rows...)
		}
	}
	return json.Marshal(struct {
		Inline [][]buttonJSON `json:"inline_keyboard"`
	}{Inline: rows})
}

type telegramBot struct {
	api     *telegramAPI
	updates func(context.Context, int64) ([]telegramUpdate, error)
	handle  func(context.Context, telegramUpdate) error
	offset  func(context.Context) (int64, error)
	save    func(context.Context, int64) error
}

func (b telegramBot) run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		offset := int64(0)
		var err error
		if b.offset != nil {
			offset, err = b.offset(ctx)
		}
		var updates []telegramUpdate
		if err == nil {
			if b.updates != nil {
				updates, err = b.updates(ctx, offset)
			} else {
				err = b.api.call(ctx, "getUpdates", map[string]any{"offset": offset, "timeout": 25, "allowed_updates": []string{"message", "callback_query"}}, &updates)
			}
		}
		if err != nil {
			if waitContext(ctx, backoff) != nil {
				return
			}
			if backoff < 30*time.Second {
				backoff *= 2
				if backoff > 30*time.Second {
					backoff = 30 * time.Second
				}
			}
			continue
		}
		backoff = time.Second
		for _, update := range updates {
			if update.ID < offset {
				continue
			}
			if b.handle != nil {
				if err := b.handle(ctx, update); err != nil {
					break
				}
			}
			if b.save != nil {
				if err := b.save(ctx, update.ID+1); err != nil {
					break
				}
			}
			offset = update.ID + 1
		}
	}
}

func waitContext(ctx context.Context, wait time.Duration) error {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
