package turnbroker

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/klauspost/compress/zstd"
	"github.com/pierrec/lz4/v4"
	"github.com/vmihailenco/msgpack/v5"

	"github.com/nikpsov/keenloom/internal/accounts"
)

const (
	defaultMAXWebSocket = "wss://api.oneme.ru/websocket"
	defaultMAXAppAddr   = "api.oneme.ru:443"
	maxWebOrigin        = "https://web.max.ru"
	maxCallsAppKey      = "CNHIJPLGDIHBABABA"
	maxFrameLimit       = 2 << 20
	maxLZ4InitBuf       = 256 << 10 // 256 КБ старт (вместо 8 МиБ на MIPS)
	maxLZ4MaxBuf        = 4 << 20   // потолок 4 МиБ
	maxDesktopUA        = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
)

var maxWebAgent = map[string]any{
	"deviceType": "WEB", "pushDeviceType": "WEBPUSH", "locale": "ru", "deviceLocale": "ru",
	"osVersion": "Windows", "deviceName": "Chrome", "headerUserAgent": maxDesktopUA, "isPwa": false,
	"appVersion": "26.12.1", "screen": "1080x1920 1.0x", "timezone": "Europe/Moscow",
}

type maxBigInt string

func init() {
	msgpack.RegisterExtDecoder(1, maxBigInt(""), func(d *msgpack.Decoder, v reflect.Value, n int) error {
		raw := make([]byte, n)
		if err := d.ReadFull(raw); err != nil {
			return err
		}
		var inner any
		if err := msgpack.Unmarshal(raw, &inner); err != nil {
			return err
		}
		v.SetString(fmt.Sprint(inner))
		return nil
	})
}

type MAXClient struct {
	HTTPClient *http.Client
	NetDialer  *net.Dialer
	WebURL     string
	AppAddr    string
	CallsURL   string
}

func NewMAXClient(httpClient *http.Client) *MAXClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &MAXClient{
		HTTPClient: httpClient,
		WebURL:     defaultMAXWebSocket,
		AppAddr:    defaultMAXAppAddr,
		CallsURL:   defaultCallsURL,
	}
}

func (c *MAXClient) FetchCallToken(ctx context.Context, secret accounts.AccountSecret, onRotate func(newToken string) error) (string, error) {
	hello := map[string]any{
		"deviceId":        secret.DeviceID,
		"userAgent":       secret.UserAgent,
		"clientSessionId": time.Now().UnixMilli(),
	}
	if secret.Transport == "web" {
		hello["userAgent"] = maxWebAgent
	}
	login := map[string]any{
		"token": secret.Token, "interactive": true, "chatsCount": 0,
		"chatsSync": 0, "contactsSync": 0, "presenceSync": 0, "draftsSync": 0,
	}

	var conn net.Conn
	switch secret.Transport {
	case "web":
		opts := &websocket.DialOptions{
			HTTPClient: c.HTTPClient,
			HTTPHeader: http.Header{
				"Origin":     []string{maxWebOrigin},
				"User-Agent": []string{maxDesktopUA},
			},
		}
		ws, _, err := websocket.Dial(ctx, c.WebURL, opts)
		if err != nil {
			return "", fmt.Errorf("MAX websocket: %w", err)
		}
		defer ws.CloseNow()
		ws.SetReadLimit(maxLZ4MaxBuf)
		conn = websocket.NetConn(ctx, ws, websocket.MessageBinary)
	case "app":
		dialer := tls.Dialer{
			NetDialer: c.NetDialer,
			Config:    &tls.Config{MinVersion: tls.VersionTLS12},
		}
		rawConn, err := dialer.DialContext(ctx, "tcp", c.AppAddr)
		if err != nil {
			return "", fmt.Errorf("MAX tls: %w", err)
		}
		defer rawConn.Close()
		deadline, ok := ctx.Deadline()
		if !ok {
			deadline = time.Now().Add(15 * time.Second)
		}
		_ = rawConn.SetDeadline(deadline)
		stopCancel := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
		defer stopCancel()
		conn = rawConn
	default:
		return "", fmt.Errorf("MAX: неизвестный транспорт %q", secret.Transport)
	}

	sess := &maxSession{conn: conn}
	if _, err := sess.exchange(6, hello); err != nil {
		return "", fmt.Errorf("MAX INIT: %w", err)
	}
	loginResp, err := sess.exchange(19, login)
	if err != nil {
		return "", err
	}

	// Сохраняем ротированный токен MAX немедленно.
	nextTok := extractRotatedToken(loginResp)
	if nextTok != "" && nextTok != secret.Token && onRotate != nil {
		if err := onRotate(nextTok); err != nil {
			return "", fmt.Errorf("MAX save rotated token: %w", err)
		}
	}

	if secret.Transport == "app" {
		if _, err := sess.exchange(8, map[string]any{}); err != nil {
			return "", fmt.Errorf("MAX op8: %w", err)
		}
	}

	callResp, err := sess.exchange(158, map[string]any{})
	if err != nil {
		return "", fmt.Errorf("MAX op158: %w", err)
	}
	callTok, _ := callResp["token"].(string)
	if callTok == "" || callTok == secret.Token || callTok == nextTok {
		return "", errors.New("MAX: отсутствует call token (op158)")
	}
	return callTok, nil
}

func (c *MAXClient) FetchTURN(
	ctx context.Context,
	secret accounts.AccountSecret,
	onRotate func(newToken string) error,
	saveConv func(convID string) error,
) (TURNLease, error) {
	callToken, err := c.FetchCallToken(ctx, secret, onRotate)
	if err != nil {
		return TURNLease{}, err
	}

	// Ошибка 1114 от MAX ожидаема — getConversationParams всё равно выдаёт TURN на сгенерированный UUID.
	return fetchConversationTURN(ctx, c.HTTPClient, okCallsTURNParams{
		Label:            "MAX Calls",
		Endpoint:         c.CallsURL,
		Origin:           maxWebOrigin,
		AppKey:           maxCallsAppKey,
		AuthToken:        callToken,
		DeviceID:         secret.DeviceID,
		ConversationID:   secret.ConversationID,
		StartPayload:     fmt.Sprintf(`{"chat_id":%s,"is_video":false}`, secret.GroupID),
		IgnoreStartError: true,
		SaveConv:         saveConv,
	})
}

type maxSession struct {
	conn net.Conn
	seq  uint16
}

func (s *maxSession) exchange(op uint16, request map[string]any) (map[string]any, error) {
	body, err := msgpack.Marshal(request)
	if err != nil {
		return nil, err
	}
	s.seq++
	frame := make([]byte, 10, 10+len(body))
	frame[0] = 10
	binary.BigEndian.PutUint16(frame[2:4], s.seq)
	binary.BigEndian.PutUint16(frame[4:6], op)
	binary.BigEndian.PutUint32(frame[6:10], uint32(len(body)))
	frame = append(frame, body...)

	if _, err := io.Copy(s.conn, bytes.NewReader(frame)); err != nil {
		return nil, err
	}

	for i := 0; i < 32; i++ {
		// 10-байтовый заголовок MAX:
		// [0]=версия(10), [1]=cmd(1=ok,3=refusal), [2:4]=seq, [4:6]=op,
		// [6]=флаг сжатия (0=raw, 0xff=zstd, иначе LZ4) и старший байт hdr[6:10], [7:10]=len24.
		var hdr [10]byte
		if _, err := io.ReadFull(s.conn, hdr[:]); err != nil {
			return nil, err
		}
		length := binary.BigEndian.Uint32(hdr[6:10]) & 0xFFFFFF
		if hdr[0] != 10 || length > maxFrameLimit {
			return nil, errors.New("MAX: некорректный бинарный фрейм")
		}
		// Пропускаем чужие фреймы (push-уведомления и т.д.) без аллокации payload в RAM.
		if binary.BigEndian.Uint16(hdr[4:6]) != op || binary.BigEndian.Uint16(hdr[2:4]) != s.seq {
			if _, err := io.CopyN(io.Discard, s.conn, int64(length)); err != nil {
				return nil, err
			}
			continue
		}
		payload := make([]byte, length)
		if _, err := io.ReadFull(s.conn, payload); err != nil {
			return nil, err
		}
		switch hdr[1] {
		case 1:
			return DecodeMAXAppBody(hdr[6], payload)
		case 3:
			refusal, _ := DecodeMAXAppBody(hdr[6], payload)
			if name, _ := refusal["error"].(string); name != "" && !strings.HasPrefix(name, "login.") {
				return nil, fmt.Errorf("MAX refused opcode %d: %s", op, name)
			}
			return nil, fmt.Errorf("%w: MAX отклонил сессию", ErrAccountExpired)
		}
	}
	return nil, errors.New("MAX: не дождались ответа")
}

// DecodeMAXAppBody декодирует тело MAX-фрейма (raw / zstd / LZ4 с динамическим ростом буфера от 256 КБ).
func DecodeMAXAppBody(flag byte, data []byte) (map[string]any, error) {
	if len(data) == 0 {
		return map[string]any{}, nil
	}
	switch flag {
	case 0:
	case 0xff:
		dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxMemory(maxLZ4MaxBuf))
		if err != nil {
			return nil, err
		}
		defer dec.Close()
		data, err = dec.DecodeAll(data, nil)
		if err != nil {
			return nil, fmt.Errorf("MAX zstd decode: %w", err)
		}
	default:
		out, err := uncompressLZ4Adaptive(data)
		if err != nil {
			return nil, err
		}
		data = out
	}

	dec := msgpack.NewDecoder(bytes.NewReader(data))
	dec.SetMapDecoder(func(d *msgpack.Decoder) (any, error) { return d.DecodeUntypedMap() })
	val, err := dec.DecodeInterface()
	if err != nil {
		return nil, fmt.Errorf("MAX msgpack decode: %w", err)
	}
	if val == nil {
		return map[string]any{}, nil
	}
	m, ok := normalizeMapKeys(val).(map[string]any)
	if !ok {
		return nil, errors.New("MAX: ответ не является объектом")
	}
	return m, nil
}

var lz4InitBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, maxLZ4InitBuf)
		return &b
	},
}

func uncompressLZ4Adaptive(src []byte) ([]byte, error) {
	// Для первого (самого частого) шага 256 КБ берём буфер из пула, чтобы не нагружать GC на MIPS.
	pooled := lz4InitBufPool.Get().(*[]byte)
	n, err := lz4.UncompressBlock(src, *pooled)
	if err == nil && n > 0 {
		out := make([]byte, n)
		copy(out, (*pooled)[:n])
		lz4InitBufPool.Put(pooled)
		return out, nil
	}
	lz4InitBufPool.Put(pooled)
	if !errors.Is(err, lz4.ErrInvalidSourceShortBuffer) {
		return nil, fmt.Errorf("MAX LZ4 decode: %w", err)
	}
	for size := maxLZ4InitBuf * 2; size <= maxLZ4MaxBuf; size *= 2 {
		buf := make([]byte, size)
		n, err := lz4.UncompressBlock(src, buf)
		if err == nil && n > 0 {
			return buf[:n], nil
		}
		if !errors.Is(err, lz4.ErrInvalidSourceShortBuffer) {
			return nil, fmt.Errorf("MAX LZ4 decode: %w", err)
		}
	}
	return nil, errors.New("MAX LZ4 decode: превышен лимит буфера 4 МиБ")
}

func normalizeMapKeys(v any) any {
	switch x := v.(type) {
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[fmt.Sprint(k)] = normalizeMapKeys(val)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeMapKeys(val)
		}
		return out
	case []any:
		for i := range x {
			x[i] = normalizeMapKeys(x[i])
		}
		return x
	case maxBigInt:
		return string(x)
	default:
		return v
	}
}

func extractRotatedToken(resp map[string]any) string {
	if ta, ok := resp["tokenAttrs"].(map[string]any); ok {
		if l, ok := ta["LOGIN"].(map[string]any); ok {
			if tok, _ := l["token"].(string); tok != "" {
				return tok
			}
		}
	}
	tok, _ := resp["token"].(string)
	return tok
}
