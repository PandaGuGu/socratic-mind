package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

type ctxKey string

const ctxClientIP ctxKey = "client-ip"

// middleware 把所有横切关注点放在一处：恢复、日志、安全头、客户端地址。
// Spring 里这些是 Filter；Go 里就是几个包装函数。
type middleware func(http.Handler) http.Handler

func chain(h http.Handler, mws ...middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// recoverer 挡住 panic。
//
// 流程层对"配置成环"这类代码缺陷是显式 panic 的（静默停住会让用户看到空白纸片），
// 所以这里必须兜住，否则一个坏配置就能带走整个进程。
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				slog.Error("请求处理 panic", "path", r.URL.Path, "panic", rec)
				writeJSON(w, http.StatusInternalServerError,
					apiError{Code: "INTERNAL", Message: "服务暂时不可用"})
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// drainBody 把没读完的请求体丢掉。
//
// 403/401 常常在读完 body 之前就返回；Go 的 http server 遇到"body 没读完"会关闭连接，
// 客户端复用连接时就会看到 connection reset（实测：审核者上传被拒 → 下一个请求直接断）。
// 在响应返回后把剩余 body 读干净，连接就能正常复用。
func drainBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			defer func() {
				_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
				_ = r.Body.Close()
			}()
		}
		next.ServeHTTP(w, r)
	})
}

// statusRecorder 让日志能记状态码与耗时。
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

func logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		// 静态资源不记，否则一个页面能刷出几十条日志，把真正要看的那几条淹掉。
		if strings.HasPrefix(r.URL.Path, "/api/") {
			slog.Info("http",
				"method", r.Method, "path", r.URL.Path,
				"status", rec.status, "ms", time.Since(start).Milliseconds())
		}
	})
}

// securityHeaders 是几条零成本的默认防护。CSP 留给部署层的反代去配，
// 因为页面里内联了样式与脚本，硬上一套 nonce 会把现有静态页面弄坏。
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// clientIP 解析限流要用的客户端地址。
//
// 只在对端确实是我们配置过的反向代理时才采信 X-Forwarded-For：
// 这个头客户端可以随便写，信了它等于把"按 IP 限流"变成"按 header 限流"。
func clientIP(trusted []*net.IPNet) middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := remoteIP(r)
			if ip != nil && isTrusted(ip, trusted) {
				if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
					first, _, _ := strings.Cut(forwarded, ",")
					if parsed := net.ParseIP(strings.TrimSpace(first)); parsed != nil {
						ip = parsed
					}
				}
			}
			if ip == nil {
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxClientIP, ip.String())))
		})
	}
}

func remoteIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}

func isTrusted(ip net.IP, trusted []*net.IPNet) bool {
	for _, block := range trusted {
		if block.Contains(ip) {
			return true
		}
	}
	return false
}

// ParseTrustedProxies 把 "172.16.0.0/12,127.0.0.1" 解析成网段列表。
// 单个地址会补成 /32 或 /128，比较逻辑就只剩一种。
func ParseTrustedProxies(raw string) []*net.IPNet {
	out := make([]*net.IPNet, 0, 4)
	for _, item := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\n'
	}) {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, block, err := net.ParseCIDR(item); err == nil {
			out = append(out, block)
			continue
		}
		if ip := net.ParseIP(item); ip != nil {
			bits := 32
			if ip.To4() == nil {
				bits = 128
			}
			out = append(out, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
		}
	}
	return out
}

func ipOf(r *http.Request) string {
	if v, ok := r.Context().Value(ctxClientIP).(string); ok {
		return v
	}
	if ip := remoteIP(r); ip != nil {
		return ip.String()
	}
	return "unknown"
}
