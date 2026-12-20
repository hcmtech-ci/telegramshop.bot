package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

func supportMediaFromMessage(m telegramMessage) (kind, body, fileID, fileName string, fileSize int64) {
	body = m.Text
	if body == "" {
		body = m.Caption
	}
	switch {
	case len(m.Photo) > 0:
		file := m.Photo[len(m.Photo)-1]
		return "photo", body, file.ID, file.Name, file.Size
	case m.Document != nil:
		return "document", body, m.Document.ID, m.Document.Name, m.Document.Size
	case m.Video != nil:
		return "video", body, m.Video.ID, m.Video.Name, m.Video.Size
	case m.Voice != nil:
		return "voice", body, m.Voice.ID, m.Voice.Name, m.Voice.Size
	case m.Text != "":
		return "text", body, "", "", 0
	}
	return "", "", "", "", 0
}

func (b goTelegramBot) replySupportCommand(ctx context.Context, chat, telegramID, updateID int64, raw string) error {
	fields := strings.Fields(raw)
	if len(fields) < 2 {
		return b.api.sendText(ctx, chat, b.template(ctx, "support_reply_usage", "အသုံးပြုပုံ: /reply [customer Telegram ID] [စာသား]", nil), nil)
	}
	customer, err := strconvParsePositive(fields[1])
	if err != nil {
		return b.api.sendText(ctx, chat, b.template(ctx, "support_customer_id_invalid", "Customer Telegram ID မမှန်ပါ။", nil), nil)
	}
	if len(fields) == 2 {
		if _, err := b.admin.authorizeTelegram(ctx, telegramID, "support"); err != nil {
			return b.api.sendText(ctx, chat, b.template(ctx, "support_permission_missing", "Support ခွင့်ပြုချက် မရှိပါ။", nil), nil)
		}
		if err := b.saveFlow(ctx, telegramID, "support-reply", telegramTopupFlow{CustomerID: customer}); err != nil {
			return err
		}
		return b.api.sendText(ctx, chat, b.template(ctx, "support_reply_prompt", "စာသား သို့မဟုတ် photo/document/video/voice ပို့ပါ။ ပယ်ဖျက်ရန် /cancel ပို့ပါ။", nil), nil)
	}
	body := strings.TrimSpace(strings.TrimPrefix(raw, fields[0]+" "+fields[1]))
	return b.saveAndSendSupportReply(ctx, telegramID, updateID, customer, "text", body, "", "", 0)
}

func (b goTelegramBot) saveAndSendSupportReply(ctx context.Context, telegramID, updateID, customer int64, kind, body, fileID, fileName string, fileSize int64) error {
	if customer < 1 || len(body) > 4000 || len(fileID) > 512 || len(fileName) > 255 || fileSize < 0 || fileSize > 50<<20 {
		return errInvalid
	}
	if kind != "text" && kind != "photo" && kind != "document" && kind != "video" && kind != "voice" {
		return errInvalid
	}
	if kind == "text" && (body == "" || fileID != "") || kind != "text" && fileID == "" {
		return errInvalid
	}
	if kind != "text" && len(body) > 1024 {
		return errInvalid
	}
	actor, err := b.admin.authorizeTelegram(ctx, telegramID, "support")
	if err != nil {
		return b.api.sendText(ctx, telegramID, b.template(ctx, "support_permission_missing", "Support ခွင့်ပြုချက် မရှိပါ။", nil), nil)
	}
	var username string
	if err := b.admin.db.QueryRowContext(ctx, "SELECT username FROM admin_accounts WHERE id=? AND active=1", actor.ID).Scan(&username); err != nil {
		return errInvalid
	}
	nonce := fmt.Sprintf("go-tg-support:%d", updateID)
	authorize := func() bool {
		current, e := b.admin.authorizeTelegram(ctx, telegramID, "support")
		return e == nil && current.ID == actor.ID
	}
	send := func() error {
		var sendErr error
		switch kind {
		case "text":
			sendErr = b.api.sendText(ctx, customer, body, nil)
		case "photo":
			sendErr = b.api.sendMediaFile(ctx, "sendPhoto", "photo", customer, fileID, body, nil)
		case "document":
			sendErr = b.api.sendMediaFile(ctx, "sendDocument", "document", customer, fileID, body, nil)
		case "video":
			sendErr = b.api.sendMediaFile(ctx, "sendVideo", "video", customer, fileID, body, nil)
		case "voice":
			sendErr = b.api.sendMediaFile(ctx, "sendVoice", "voice", customer, fileID, body, nil)
		}
		return sendErr
	}
	delivery, err := deliverSupportReply(ctx, b.shop, actor, username, nonce, customer, kind, body, fileID, fileName, fileSize, authorize, send, b.now)
	if errors.Is(err, errConflict) {
		return b.api.sendText(ctx, telegramID, b.template(ctx, "support_update_duplicate", "ဤ Telegram update ကို လုပ်ဆောင်ပြီး သို့မဟုတ် စောင့်ဆိုင်းနေပါသည်။ ထပ်မပို့ပါ။", nil), nil)
	}
	if err != nil {
		return b.api.sendText(ctx, telegramID, b.template(ctx, "support_conversation_missing", "Support conversation မရရှိနိုင်ပါ။", nil), nil)
	}
	if delivery != "sent" {
		return b.api.sendText(ctx, telegramID, b.template(ctx, "support_reply_unconfirmed", "Telegram ပို့မှုအခြေအနေ မသေချာပါ။ ထပ်မပို့ထားပါ။ Support history ကိုစစ်ပါ။", nil), nil)
	}
	return b.api.sendText(ctx, telegramID, b.template(ctx, "support_reply_sent", "Support reply ပို့ပြီး မှတ်တမ်းထဲသိမ်းထားပါပြီ။", nil), nil)
}

// Claim before sending; an interrupted or ambiguous send is never retried automatically.
func deliverSupportReply(ctx context.Context, shop *sql.DB, actor securityActor, username, nonce string, customer int64, kind, body, fileID, fileName string, fileSize int64, authorize func() bool, send func() error, now func() time.Time) (string, error) {
	if customer < 1 || nonce == "" || len(body) > 4000 || len(fileID) > 512 || len(fileName) > 255 || fileSize < 0 || fileSize > 50<<20 {
		return "", errInvalid
	}
	if kind != "text" && kind != "photo" && kind != "document" && kind != "video" && kind != "voice" {
		return "", errInvalid
	}
	if kind == "text" && (body == "" || fileID != "") || kind != "text" && (fileID == "" || len(body) > 1024) {
		return "", errInvalid
	}
	stamp := now().UTC().Format(time.RFC3339Nano)
	var size any
	if fileSize > 0 {
		size = fileSize
	}
	var name any
	if fileName != "" {
		name = fileName
	}
	var messageID int64
	err := financeTransaction(ctx, shop, func(c *sql.Conn) error {
		if !authorize() {
			return errInvalid
		}
		var exists int
		if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", customer).Scan(&exists); err != nil || exists != 1 {
			return errInvalid
		}
		if strings.HasPrefix(nonce, "web-support:") {
			var unresolved int
			if err := c.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM support_messages WHERE customer_id=? AND direction='outgoing' AND body=? AND delivery IN ('sending','unconfirmed'))", customer, body).Scan(&unresolved); err != nil {
				return err
			}
			if unresolved != 0 {
				return errConflict
			}
		}
		var incoming int64
		if err := c.QueryRowContext(ctx, "SELECT last_incoming_id FROM support_conversations WHERE customer_id=?", customer).Scan(&incoming); err != nil {
			return err
		}
		result, err := c.ExecContext(ctx, `INSERT INTO support_messages(customer_id,direction,kind,body,telegram_file_id,file_name,file_size,created_at,delivery,reply_nonce,actor_id,actor_username,actor_role,seen_incoming_id)
 VALUES(?,'outgoing',?,?,?,?,?,?,'sending',?,?,?,?,?) ON CONFLICT(reply_nonce) DO NOTHING`, customer, kind, body, nullString(fileID), name, size, stamp, nonce, actor.ID, username, actor.Role, incoming)
		if err != nil {
			return err
		}
		changed, _ := result.RowsAffected()
		if changed != 1 {
			return errConflict
		}
		messageID, err = result.LastInsertId()
		if err != nil {
			return err
		}
		_, err = c.ExecContext(ctx, "UPDATE support_conversations SET last_message_id=?,read_through_id=max(read_through_id,?) WHERE customer_id=?", messageID, incoming, customer)
		return err
	})
	if err != nil {
		return "", err
	}
	sendErr := send()
	delivery, action := "sent", "reply_sent"
	if sendErr != nil {
		delivery, action = "unconfirmed", "reply_unconfirmed"
	}
	settleErr := financeTransaction(context.WithoutCancel(ctx), shop, func(c *sql.Conn) error {
		if _, err := c.ExecContext(ctx, "UPDATE support_messages SET delivery=? WHERE id=? AND reply_nonce=? AND delivery='sending'", delivery, messageID, nonce); err != nil {
			return err
		}
		_, err := c.ExecContext(ctx, `INSERT INTO support_events(customer_id,message_id,action,actor_id,actor_username,actor_role,created_at) VALUES(?,?,?,?,?,?,?)`, customer, messageID, action, actor.ID, username, actor.Role, now().UTC().Format(time.RFC3339Nano))
		return err
	})
	return delivery, settleErr
}

func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func strconvParsePositive(raw string) (int64, error) {
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 1 {
		return 0, errInvalid
	}
	return value, nil
}
