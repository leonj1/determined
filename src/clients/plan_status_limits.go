package clients

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	// statusMaxRequestBodyBytes bounds every status-page POST body except the
	// chat frame endpoint, which already uses webSocketMaxFrame.
	statusMaxRequestBodyBytes int64 = 1 << 16
	// statusMaxActiveStreams bounds concurrent long-lived SSE and WebSocket
	// streams so they cannot exhaust goroutines or subscriptions.
	statusMaxActiveStreams      = 32
	statusMaxActiveStreamsPerIP = 8
	// statusStreamRateBurst and statusStreamRatePerSecond govern how quickly a
	// single peer may open new streams; the burst matches the per-IP active cap
	// so a browser's normal reconnect does not immediately fail.
	statusStreamRateBurst     = 8.0
	statusStreamRatePerSecond = 1.0
	statusStreamVisitorTTL    = 10 * time.Minute
	statusStreamVisitorLimit  = 1024
)

type streamAdmission int

const (
	streamAdmitted streamAdmission = iota
	streamRateLimited
	streamIPCapacityLimited
	streamGlobalCapacityLimited
)

// statusStreamLimiter enforces both an active-stream ceiling (globally and per
// peer) and a per-peer token bucket for admitting new streams.
type statusStreamLimiter struct {
	mu        sync.Mutex
	now       func() time.Time
	total     int
	perIP     map[string]int
	visitors  map[string]*statusRateBucket
	lastPrune time.Time
}

type statusRateBucket struct {
	tokens  float64
	updated time.Time
	seen    time.Time
}

func newStatusStreamLimiter() *statusStreamLimiter {
	return &statusStreamLimiter{
		now:      time.Now,
		perIP:    make(map[string]int),
		visitors: make(map[string]*statusRateBucket),
	}
}

func (l *statusStreamLimiter) admit(ip string) streamAdmission {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.pruneLocked(now)
	bucket := l.bucketLocked(ip, now)
	if bucket.tokens < 1 {
		return streamRateLimited
	}
	if l.total >= statusMaxActiveStreams {
		return streamGlobalCapacityLimited
	}
	if l.perIP[ip] >= statusMaxActiveStreamsPerIP {
		return streamIPCapacityLimited
	}
	bucket.tokens--
	l.total++
	l.perIP[ip]++
	return streamAdmitted
}

func (l *statusStreamLimiter) release(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.total > 0 {
		l.total--
	}
	count, ok := l.perIP[ip]
	if !ok {
		return
	}
	if count <= 1 {
		delete(l.perIP, ip)
		return
	}
	l.perIP[ip] = count - 1
}

func (l *statusStreamLimiter) bucketLocked(ip string, now time.Time) *statusRateBucket {
	bucket, ok := l.visitors[ip]
	if !ok {
		bucket = &statusRateBucket{tokens: statusStreamRateBurst, updated: now}
		l.visitors[ip] = bucket
	}
	if elapsed := now.Sub(bucket.updated).Seconds(); elapsed > 0 {
		bucket.tokens += elapsed * statusStreamRatePerSecond
		if bucket.tokens > statusStreamRateBurst {
			bucket.tokens = statusStreamRateBurst
		}
		bucket.updated = now
	}
	bucket.seen = now
	return bucket
}

func (l *statusStreamLimiter) pruneLocked(now time.Time) {
	if now.Sub(l.lastPrune) < time.Minute && len(l.visitors) < statusStreamVisitorLimit {
		return
	}
	for ip, bucket := range l.visitors {
		if now.Sub(bucket.seen) > statusStreamVisitorTTL {
			delete(l.visitors, ip)
		}
	}
	l.lastPrune = now
}

func (s *PlanStatusServer) streamLimiter() *statusStreamLimiter {
	s.streamsOnce.Do(func() { s.streams = newStatusStreamLimiter() })
	return s.streams
}

func (s *PlanStatusServer) admitStream(w http.ResponseWriter, r *http.Request) (string, bool) {
	ip := statusRequestIP(r)
	switch s.streamLimiter().admit(ip) {
	case streamAdmitted:
		return ip, true
	case streamRateLimited, streamIPCapacityLimited:
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many connections", http.StatusTooManyRequests)
	default:
		w.Header().Set("Retry-After", "1")
		http.Error(w, "too many active connections", http.StatusServiceUnavailable)
	}
	return "", false
}

func (s *PlanStatusServer) releaseStream(ip string) {
	s.streamLimiter().release(ip)
}

func statusRequestIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// decodeJSONBody reads exactly one JSON value under a hard byte limit. A
// payload that exceeds the limit is rejected with 413 and trailing data is
// rejected as invalid so oversized bodies cannot hide behind a valid prefix.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, limit int64, destination any, invalidMessage string) bool {
	if r.ContentLength > limit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	if r.Body == nil {
		http.Error(w, invalidMessage, http.StatusBadRequest)
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	if err := decoder.Decode(destination); err != nil {
		writeRequestBodyError(w, err, invalidMessage)
		return false
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			http.Error(w, invalidMessage, http.StatusBadRequest)
			return false
		}
		writeRequestBodyError(w, err, invalidMessage)
		return false
	}
	return true
}

// drainLimitedBody bounds endpoints that do not need a payload but still
// accept a request body, so neither a declared oversized body nor a chunked
// one can stream unbounded data at the server.
func drainLimitedBody(w http.ResponseWriter, r *http.Request, limit int64) bool {
	if r.ContentLength > limit {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return false
	}
	if r.Body == nil {
		return true
	}
	if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, limit)); err != nil {
		writeRequestBodyError(w, err, "invalid request body")
		return false
	}
	return true
}

func writeRequestBodyError(w http.ResponseWriter, err error, invalidMessage string) {
	var maxBytesError *http.MaxBytesError
	if errors.As(err, &maxBytesError) {
		http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		return
	}
	http.Error(w, invalidMessage, http.StatusBadRequest)
}
