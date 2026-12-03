package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
	"unicode/utf8"

	"quietdesk/account/wire"
)

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Error(w http.ResponseWriter, code wire.ErrorCode, message string) {
	Failure(w, wire.ErrorResponse{Error: wire.APIError{Code: code, Message: message}})
}

func Failure(w http.ResponseWriter, failure wire.ErrorResponse) {
	JSON(w, failure.Error.Code.HTTPStatus(), failure)
}

func ReadBody(r *http.Request) ([]byte, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return nil, errors.New("expected application/json")
	}
	body, err := io.ReadAll(r.Body)
	if err == nil && !utf8.Valid(body) {
		return nil, errors.New("expected UTF-8 JSON")
	}
	return body, err
}

func ReadJSON(r *http.Request, into any) error {
	body, err := ReadBody(r)
	if err != nil {
		return err
	}
	return DecodeJSON(body, into)
}

func DecodeJSON(body []byte, into any) error {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return errors.New("expected a JSON object")
	}
	return json.Unmarshal(body, into)
}

type ProxyPolicy struct {
	Enabled bool
	Trusted []netip.Prefix
}

func (p ProxyPolicy) SourceIP(r *http.Request) netip.Addr {
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, _ := netip.ParseAddr(remote)
	peer = peer.Unmap().WithZone("")
	if !p.Enabled || !p.trusts(peer) {
		return peer
	}
	chain := r.Header.Values("X-Forwarded-For")
	if len(chain) == 0 {
		return peer
	}
	last := chain[len(chain)-1]
	last = last[strings.LastIndexByte(last, ',')+1:]
	ip, err := netip.ParseAddr(strings.TrimSpace(last))
	if err != nil || ip.Zone() != "" {
		return peer
	}
	return ip.Unmap()
}

// HTTPS reports direct TLS or an HTTPS indication from a configured reverse proxy.
func (p ProxyPolicy) HTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, _ := netip.ParseAddr(remote)
	proto := r.Header.Values("X-Forwarded-Proto")
	return p.Enabled && p.trusts(peer.Unmap().WithZone("")) && len(proto) == 1 && proto[0] == "https"
}

func (p ProxyPolicy) trusts(peer netip.Addr) bool {
	if peer.IsLoopback() {
		return true
	}
	for _, prefix := range p.Trusted {
		if prefix.Contains(peer) {
			return true
		}
	}
	return false
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *statusWriter) Write(data []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.ResponseWriter.Write(data)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func Handler(mux *http.ServeMux, proxy ProxyPolicy, logger *slog.Logger) http.Handler {
	return MeasuredHandler(mux, proxy, logger, nil)
}

func MeasuredHandler(mux *http.ServeMux, proxy ProxyPolicy, logger *slog.Logger, metrics *RequestMetrics) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		start := time.Now()
		w := &statusWriter{ResponseWriter: writer}
		_, pattern := mux.Handler(request)
		route := ""
		// ServeMux also returns redirect paths as patterns. Log only registered templates.
		if strings.HasPrefix(pattern, request.Method+" /") {
			route = pattern
		}
		api := strings.HasPrefix(request.URL.Path, wire.APIPrefix+"/") || request.URL.Path == wire.APIPrefix
		defer func() {
			if recover() != nil {
				logger.Error("HTTP handler panic", "route", route)
				if w.status != 0 {
					metrics.record(route, http.StatusInternalServerError)
					panic(http.ErrAbortHandler)
				}
				if api {
					Error(w, wire.CodeUnavailable, "服务暂不可用")
				} else {
					http.Error(w, "服务暂不可用", http.StatusServiceUnavailable)
				}
			}
			status := w.status
			canceled := status == 0 && request.Context().Err() == context.Canceled
			if !canceled {
				if status == 0 {
					status = http.StatusOK
				}
				metrics.record(route, status)
			}
			logger.Info("HTTP request", "route", route, "status", w.status, "canceled_before_response", canceled,
				"ip", proxy.SourceIP(request).String(), "elapsed", time.Since(start))
		}()
		if api {
			w.Header().Set("Cache-Control", "no-store")
			if pattern == "" {
				Error(w, wire.CodeNotFound, "接口不存在")
				return
			}
			if request.ContentLength > wire.MaxAPIBodyBytes {
				Error(w, wire.CodeBadRequest, "请求内容过大")
				return
			}
			request.Body = http.MaxBytesReader(w, request.Body, wire.MaxAPIBodyBytes)
		}
		mux.ServeHTTP(w, request)
	})
}
