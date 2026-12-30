package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// openStream 发起流式 GET 请求（SSE），复用凭据解析，不使用普通请求的 15 秒超时。
// 非 2xx 响应读取 JSON 错误体并按 cloudError 返回；成功时由调用方关闭 body。
func (c *cloudClient) openStream(ctx context.Context, path string, query url.Values) (io.ReadCloser, error) {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	streamHTTP := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	retried := false
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		token, err := c.bearer(ctx, retried)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "text/event-stream")
		res, err := streamHTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("无法连接 Soulink Cloud（%s）：%w", c.base, err)
		}
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			return res.Body, nil
		}
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if readErr != nil {
			return nil, errors.New("读取 Cloud 响应失败")
		}
		if res.StatusCode == http.StatusUnauthorized && c.oidc && !retried {
			retried = true
			continue
		}
		return nil, parseCloudError(res.StatusCode, body)
	}
}

// readSSE 按 SSE 帧格式逐事件解析：以空行分帧，忽略 `:` 注释（心跳），
// 支持 `event`/`data` 字段。handler 返回错误时立即停止读取并返回该错误。
func readSSE(r io.Reader, handler func(event, data string) error) error {
	br := bufio.NewReaderSize(r, 64*1024)
	event := ""
	data := make([]string, 0, 1)
	dispatch := func() error {
		if event == "" && len(data) == 0 {
			return nil
		}
		name := event
		if name == "" {
			name = "message"
		}
		if err := handler(name, strings.Join(data, "\n")); err != nil {
			return err
		}
		event = ""
		data = data[:0]
		return nil
	}
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\r\n")
			switch {
			case line == "":
				if herr := dispatch(); herr != nil {
					return herr
				}
			case strings.HasPrefix(line, ":"):
				// 心跳或注释，忽略。
			default:
				if field, value, ok := strings.Cut(line, ":"); ok {
					value = strings.TrimPrefix(value, " ")
					switch field {
					case "event":
						event = value
					case "data":
						data = append(data, value)
					}
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// sseErrorStatus 为 SSE error 帧推断 HTTP 状态语义（帧内只携带 Error 对象，无 HTTP 状态）。
var sseErrorStatus = map[string]int{
	"forbidden":             http.StatusForbidden,
	"not_found":             http.StatusNotFound,
	"invalid_request":       http.StatusBadRequest,
	"environment_not_ready": http.StatusConflict,
	"log_not_available":     http.StatusConflict,
	"too_many_streams":      http.StatusTooManyRequests,
	"stream_rate_limited":   http.StatusTooManyRequests,
	"slow_consumer":         http.StatusTooManyRequests,
	"stream_expired":        http.StatusGatewayTimeout,
	"cluster_unavailable":   http.StatusServiceUnavailable,
	"service_unavailable":   http.StatusServiceUnavailable,
	"upstream_forbidden":    http.StatusForbidden,
	"upstream_timeout":      http.StatusGatewayTimeout,
	"upstream_error":        http.StatusBadGateway,
	"internal_error":        http.StatusInternalServerError,
}

// cloudErrorFromEvent 把 SSE error 帧的 data 解析为 cloudError。
func cloudErrorFromEvent(data string) *cloudError {
	ce := &cloudError{Status: http.StatusBadGateway}
	_ = json.Unmarshal([]byte(data), ce)
	if ce.Code == "" {
		ce.Code = "stream_error"
	}
	if status, ok := sseErrorStatus[ce.Code]; ok {
		ce.Status = status
	}
	return ce
}
