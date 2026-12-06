package ndms

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
)

const DefaultSCGISocket = "/var/run/ndm.scgi.socket"

// doSCGI выполняет RCI-запрос через Unix-сокет /var/run/ndm.scgi.socket
// (fallback для KeeneticOS 5.01.C.9, где 127.0.0.1:79/rci отвечает 403 X-Detail 0x1867).
func doSCGI(ctx context.Context, socketPath, method, rciPath, contentType string, body []byte, userAgent string) (int, []byte, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return 0, nil, fmt.Errorf("dial scgi %s: %w", socketPath, err)
	}
	defer conn.Close()

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	reqURI := "/rci" + rciPath
	uriPath, query, _ := strings.Cut(reqURI, "?")

	// CONTENT_LENGTH обязан быть первым заголовком по спецификации SCGI.
	headers := [][2]string{
		{"CONTENT_LENGTH", strconv.Itoa(len(body))},
		{"SCGI", "1"},
		{"REQUEST_METHOD", method},
		{"REQUEST_URI", reqURI},
		{"NORMALIZED_URI", uriPath},
		{"QUERY_STRING", query},
		{"CONTENT_TYPE", contentType},
		{"SERVER_PROTOCOL", "HTTP/1.1"},
		{"REMOTE_ADDR", "127.0.0.1"},
		{"SERVER_ADDR", "127.0.0.1"},
		{"SERVER_PORT", "79"},
		{"HTTP_HOST", "127.0.0.1:79"},
		{"REMOTE_IDENT", userAgent},
		{"SCGI_AGENT", "http/rci"},
		{"AUTH_ALLOWED", "1"},
	}

	var hdrBuf bytes.Buffer
	for _, kv := range headers {
		hdrBuf.WriteString(kv[0])
		hdrBuf.WriteByte(0)
		hdrBuf.WriteString(kv[1])
		hdrBuf.WriteByte(0)
	}
	var frame bytes.Buffer
	frame.WriteString(strconv.Itoa(hdrBuf.Len()))
	frame.WriteByte(':')
	frame.Write(hdrBuf.Bytes())
	frame.WriteByte(',')
	frame.Write(body)

	if _, err := conn.Write(frame.Bytes()); err != nil {
		return 0, nil, fmt.Errorf("write scgi: %w", err)
	}

	return parseCGIResponse(conn)
}

func parseCGIResponse(r io.Reader) (int, []byte, error) {
	br := bufio.NewReader(r)
	status := http.StatusOK
	for {
		line, err := br.ReadString('\n')
		if err != nil && err != io.EOF {
			return 0, nil, fmt.Errorf("read scgi headers: %w", err)
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			break
		}
		if k, v, ok := strings.Cut(trimmed, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Status") {
			fields := strings.Fields(strings.TrimSpace(v))
			if len(fields) > 0 {
				if code, convErr := strconv.Atoi(fields[0]); convErr == nil {
					status = code
				}
			}
		}
		if err == io.EOF {
			break
		}
	}
	respBody, err := io.ReadAll(io.LimitReader(br, 16<<20))
	if err != nil {
		return status, nil, fmt.Errorf("read scgi body: %w", err)
	}
	return status, respBody, nil
}
