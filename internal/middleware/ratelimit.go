package middleware

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

// RateLimitOpts configures the rate limit middleware.
type RateLimitOpts struct {
	Redis      *redis.Client
	Log        logf.Logger
	Max        int           // Maximum attempts within the window.
	Window     time.Duration // Fixed window duration.
	KeyPrefix  string        // Redis key prefix (e.g., "login", "register").
	TrustProxy bool          // Trust X-Forwarded-For / X-Real-IP headers.
}

// RateLimit returns a fastglue middleware that enforces a fixed-window
// rate limit per client IP using Redis INCR + EXPIRE.
// It fails open: if Redis is unavailable the request is allowed through.
func RateLimit(opts RateLimitOpts) fastglue.FastMiddleware {
	return func(r *fastglue.Request) *fastglue.Request {
		ip := extractClientIP(r, opts.TrustProxy)
		key := fmt.Sprintf("ratelimit:%s:%s", opts.KeyPrefix, ip)
		return enforce(opts, r, key)
	}
}

// UserAwareRateLimit returns a middleware that keys by authenticated user ID
// when available, falling back to client IP for unauthenticated requests.
// This prevents shared-IP environments (VPNs, offices) from pooling quotas.
func UserAwareRateLimit(opts RateLimitOpts) fastglue.FastMiddleware {
	return func(r *fastglue.Request) *fastglue.Request {
		identity := ""
		if uid, ok := r.RequestCtx.UserValue(ContextKeyUserID).(uuid.UUID); ok && uid != uuid.Nil {
			identity = "u:" + uid.String()
		} else {
			identity = "ip:" + extractClientIP(r, opts.TrustProxy)
		}
		key := fmt.Sprintf("ratelimit:%s:%s", opts.KeyPrefix, identity)
		return enforce(opts, r, key)
	}
}

// enforce applies the fixed-window limit for an already-computed key. It writes
// a 429 envelope and returns nil when the limit is exceeded, returns the request
// unchanged otherwise, and fails open (allows the request) if Redis is down.
func enforce(opts RateLimitOpts, r *fastglue.Request, key string) *fastglue.Request {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	count, err := opts.Redis.Incr(ctx, key).Result()
	if err != nil {
		// Fail open — log and allow request.
		opts.Log.Error("Rate limit Redis INCR failed", "error", err, "key", key)
		return r
	}

	// Set expiry on first increment (new window).
	if count == 1 {
		if err := opts.Redis.Expire(ctx, key, opts.Window).Err(); err != nil {
			opts.Log.Error("Rate limit Redis EXPIRE failed", "error", err, "key", key)
		}
	}

	if count > int64(opts.Max) {
		// Look up remaining TTL for Retry-After header.
		ttl, err := opts.Redis.TTL(ctx, key).Result()
		if err != nil || ttl < 0 {
			ttl = opts.Window
		}
		retryAfter := max(int(ttl.Seconds()), 1)

		r.RequestCtx.Response.Header.Set("Retry-After", fmt.Sprintf("%d", retryAfter))
		_ = r.SendErrorEnvelope(fasthttp.StatusTooManyRequests,
			"Too many requests. Please try again later.", nil, "")
		return nil
	}

	return r
}

// extractClientIP returns the client IP address from the request.
// When trustProxy is true, it checks X-Forwarded-For and X-Real-IP headers first.
func extractClientIP(r *fastglue.Request, trustProxy bool) string {
	if trustProxy {
		// X-Forwarded-For is a chain "client, proxy1, proxy2" where every hop
		// appends the address it received the request from. Only the last
		// entry was written by our own proxy; anything before it came from the
		// client and can be made up.
		if xff := string(r.RequestCtx.Request.Header.Peek("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			ip := strings.TrimSpace(parts[len(parts)-1])
			if ip != "" {
				return ip
			}
		}
		if realIP := string(r.RequestCtx.Request.Header.Peek("X-Real-IP")); realIP != "" {
			return strings.TrimSpace(realIP)
		}
	}

	// Fall back to RemoteAddr (strip port).
	addr := r.RequestCtx.RemoteAddr().String()
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

// Allow counts one attempt against key (for example a sign-in email) in a
// fixed window and reports whether it is still within max. It fails open when
// Redis is unavailable, like the IP limits.
func Allow(ctx context.Context, rdb *redis.Client, key string, maxAttempts int, window time.Duration) (bool, time.Duration) {
	if rdb == nil || maxAttempts <= 0 {
		return true, 0
	}
	count, err := rdb.Incr(ctx, key).Result()
	if err != nil {
		return true, 0
	}
	if count == 1 {
		rdb.Expire(ctx, key, window)
	}
	if count > int64(maxAttempts) {
		ttl, err := rdb.TTL(ctx, key).Result()
		if err != nil || ttl < 0 {
			ttl = window
		}
		return false, ttl
	}
	return true, 0
}
