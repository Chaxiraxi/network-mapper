package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	serverVersion = "0.10.2"
	maxStreams    = 4
	maxDuration   = 10 * time.Second
	transferLimit = 20 * time.Second
	idleTimeout   = 5 * time.Second
	blockSize     = 64 * 1024
)

type config struct {
	token, serverID, basePath, port string
	communityAdminAccountID         string
}

func loadTransportConfig() (config, error) {
	c := config{
		token: os.Getenv("BEARER_TOKEN"), serverID: os.Getenv("SERVER_ID"),
		basePath: os.Getenv("BASE_PATH"), port: os.Getenv("PORT"),
		communityAdminAccountID: strings.ToLower(os.Getenv("NM_COMMUNITY_ADMIN_ACCOUNT_ID")),
	}
	if c.communityAdminAccountID != "" && !validUUID(c.communityAdminAccountID) {
		return c, errors.New("NM_COMMUNITY_ADMIN_ACCOUNT_ID must be an account UUID")
	}
	if c.serverID == "" {
		return c, errors.New("SERVER_ID must be a stable, nonempty identifier")
	}
	if len(c.serverID) > 256 || strings.TrimSpace(c.serverID) != c.serverID {
		return c, errors.New("invalid SERVER_ID")
	}
	if c.basePath == "/" {
		c.basePath = ""
	}
	if c.basePath != "" {
		if !strings.HasPrefix(c.basePath, "/") || strings.ContainsAny(c.basePath, "?#%\\") {
			return c, errors.New("BASE_PATH must be an absolute path without query or fragment")
		}
		c.basePath = strings.TrimSuffix(c.basePath, "/")
		if path.Clean(c.basePath) != c.basePath {
			return c, errors.New("BASE_PATH must be a clean absolute path")
		}
	}
	if c.port == "" {
		c.port = "8080"
	}
	p, err := strconv.Atoi(c.port)
	if err != nil || p < 1 || p > 65535 {
		return c, errors.New("invalid PORT")
	}
	return c, nil
}

func loadConfig() (config, error) {
	c, err := loadTransportConfig()
	if err != nil {
		return c, err
	}
	if c.token == "" || strings.ContainsAny(c.token, " \t\r\n") {
		return c, errors.New("BEARER_TOKEN must be nonempty and contain no whitespace")
	}
	return c, nil
}

type api struct {
	tokenHash   [32]byte
	serverID    string
	basePath    string
	slots       chan struct{}
	accountAuth func(*http.Request, string) bool
}

func newAPI(c config) *api {
	return &api{tokenHash: sha256.Sum256([]byte(c.token)), serverID: c.serverID, basePath: c.basePath, slots: make(chan struct{}, maxStreams)}
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// Enable early errors without draining an unbounded HTTP/1.1 upload first.
	_ = http.NewResponseController(w).EnableFullDuplex()
	token := bearer(r.Header.Values("Authorization"))
	authenticated := false
	if token != "" {
		if a.accountAuth != nil {
			authenticated = a.accountAuth(r, token)
		} else {
			hash := sha256.Sum256([]byte(token))
			authenticated = subtle.ConstantTimeCompare(hash[:], a.tokenHash[:]) == 1
		}
	}
	if !authenticated {
		a.unauthorized(w, r)
		return
	}

	var method string
	switch r.URL.Path {
	case a.basePath + "/v1/ping", a.basePath + "/v1/capabilities", a.basePath + "/v1/download":
		method = http.MethodGet
	case a.basePath + "/v1/upload":
		method = http.MethodPost
	default:
		reject(w, r, http.StatusNotFound, "route not found")
		return
	}
	if r.Method != method {
		w.Header().Set("Allow", method)
		reject(w, r, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if r.URL.Path == a.basePath+"/v1/ping" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == a.basePath+"/v1/capabilities" {
		writeJSON(w, http.StatusOK, struct {
			APIVersion         int    `json:"apiVersion"`
			ServerID           string `json:"serverId"`
			ServerVersion      string `json:"serverVersion"`
			MaxParallelStreams int    `json:"maxParallelStreams"`
			MaxDurationMs      int64  `json:"maxDurationMs"`
			StreamingUpload    bool   `json:"streamingUpload"`
		}{1, a.serverID, serverVersion, maxStreams, maxDuration.Milliseconds(), true})
		return
	}

	p, err := parseTransfer(r)
	if err != nil {
		reject(w, r, http.StatusBadRequest, "invalid transfer parameters")
		return
	}
	if method == http.MethodPost && (r.Header.Get("Content-Type") != "application/octet-stream" ||
		(r.Header.Get("Content-Encoding") != "" && r.Header.Get("Content-Encoding") != "identity")) {
		reject(w, r, http.StatusBadRequest, "uncompressed application/octet-stream required")
		return
	}
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
	default:
		w.Header().Set("Retry-After", "1")
		reject(w, r, http.StatusTooManyRequests, "transfer capacity busy")
		return
	}
	w.Header().Set("X-Test-Id", p.testID)
	w.Header().Set("X-Stream-Id", strconv.Itoa(p.streamID))
	if method == http.MethodGet {
		download(w, r, p)
	} else {
		upload(w, r, p)
	}
}

func (a *api) unauthorized(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="network-mapper"`)
	reject(w, r, http.StatusUnauthorized, "unauthorized")
}

func reject(w http.ResponseWriter, r *http.Request, status int, message string) {
	if r.Body != nil && r.Body != http.NoBody {
		w.Header().Set("Connection", "close")
	}
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

type transfer struct {
	testID   string
	streamID int
	duration time.Duration
	warmup   time.Duration
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, ch := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if ch != '-' {
				return false
			}
		} else if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')) {
			return false
		}
	}
	return true
}

func parseTransfer(r *http.Request) (transfer, error) {
	var p transfer
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return p, err
	}
	if len(q["testId"]) != 1 || !validUUID(q.Get("testId")) || len(q["streamId"]) != 1 {
		return p, errors.New("invalid identity")
	}
	p.testID = q.Get("testId")
	stream := q.Get("streamId")
	if len(stream) != 1 || stream[0] < '0' || stream[0] > '3' {
		return p, errors.New("invalid stream")
	}
	p.streamID = int(stream[0] - '0')
	key, min := "durationMs", int64(1)
	if r.Method == http.MethodPost {
		key, min = "warmupMs", 0
	}
	if len(q[key]) != 1 {
		return p, errors.New("missing or duplicate duration")
	}
	value := q.Get(key)
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return p, errors.New("invalid duration")
		}
	}
	ms, err := strconv.ParseInt(value, 10, 64)
	if err != nil || ms < min || ms > maxDuration.Milliseconds() {
		return p, errors.New("duration out of range")
	}
	if r.Method == http.MethodPost {
		p.warmup = time.Duration(ms) * time.Millisecond
	} else {
		p.duration = time.Duration(ms) * time.Millisecond
	}
	return p, nil
}

func download(w http.ResponseWriter, r *http.Request, p transfer) {
	// A fresh AES-CTR stream avoids compressible repeating/zero-filled payloads
	// without making the operating system's random source the throughput limit.
	var key [32]byte
	var iv [aes.BlockSize]byte
	if _, err := rand.Read(key[:]); err != nil {
		reject(w, r, http.StatusServiceUnavailable, "data generator unavailable")
		return
	}
	if _, err := rand.Read(iv[:]); err != nil {
		reject(w, r, http.StatusServiceUnavailable, "data generator unavailable")
		return
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		reject(w, r, http.StatusServiceUnavailable, "data generator unavailable")
		return
	}
	stream := cipher.NewCTR(block, iv[:])
	buf, zeros := make([]byte, blockSize), make([]byte, blockSize)
	w.Header().Set("Content-Type", "application/octet-stream")
	controller := http.NewResponseController(w)
	start := time.Now()
	end, hardEnd := start.Add(p.duration), start.Add(transferLimit)
	for time.Now().Before(end) {
		if r.Context().Err() != nil {
			return
		}
		_ = controller.SetWriteDeadline(earlier(time.Now().Add(idleTimeout), hardEnd))
		stream.XORKeyStream(buf, zeros)
		if _, err := w.Write(buf); err != nil {
			panic(http.ErrAbortHandler)
		}
		if err := controller.Flush(); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	// Leave time for net/http to send the terminating chunk, including on reuse.
	_ = controller.SetWriteDeadline(time.Now().Add(idleTimeout))
}

type uploadResult struct {
	TestID                  string          `json:"testId"`
	StreamID                int             `json:"streamId"`
	ReceivedBytes           int64           `json:"receivedBytes"`
	ReceiveDurationNs       int64           `json:"receiveDurationNs"`
	MeasuredBytes           int64           `json:"measuredBytes"`
	MeasuredDurationNs      int64           `json:"measuredDurationNs"`
	Complete                bool            `json:"complete"`
	ReceiveWindowsAvailable bool            `json:"receiveWindowsAvailable"`
	ReceiveWindows          []receiveWindow `json:"receiveWindows"`
}

type receiveWindow struct {
	OffsetNs      int64 `json:"offsetNs"`
	DurationNs    int64 `json:"durationNs"`
	ReceivedBytes int64 `json:"receivedBytes"`
}

const maxReceiveWindows = int(transferLimit / time.Second)

type receiveStats struct {
	first   time.Time
	warmup  time.Duration
	result  uploadResult
	windows [maxReceiveWindows]int64
}

func (s *receiveStats) record(n int, now time.Time) {
	if n == 0 {
		return
	}
	if s.first.IsZero() {
		s.first = now
	}
	elapsed := now.Sub(s.first)
	s.result.ReceivedBytes += int64(n)
	s.result.ReceiveDurationNs = elapsed.Nanoseconds()
	if elapsed < s.warmup {
		return
	}
	measured := elapsed - s.warmup
	s.result.MeasuredBytes += int64(n)
	s.result.MeasuredDurationNs = measured.Nanoseconds()
	if measured <= transferLimit {
		s.windows[receiveWindowIndex(measured)] += int64(n)
	}
}

// Include a block on a right boundary in the window just ending. This
// preserves its bytes without adding a spurious zero-duration next window.
func receiveWindowIndex(measured time.Duration) int {
	if measured == 0 {
		return 0
	}
	return int((measured - 1) / time.Second)
}

func (s *receiveStats) acknowledgeWindows() {
	s.result.ReceiveWindows = []receiveWindow{}
	measured := time.Duration(s.result.MeasuredDurationNs)
	if measured > transferLimit {
		// A delayed goroutine can timestamp a completed read past the deadline.
		// Keep historical counters, but do not publish a truncated series.
		return
	}
	s.result.ReceiveWindowsAvailable = true
	if s.result.MeasuredBytes == 0 {
		return
	}
	series := make([]receiveWindow, receiveWindowIndex(measured)+1)
	for i := range series {
		start := time.Duration(i) * time.Second
		series[i] = receiveWindow{
			OffsetNs:      (s.warmup + start).Nanoseconds(),
			DurationNs:    min(time.Second, measured-start).Nanoseconds(),
			ReceivedBytes: s.windows[i],
		}
	}
	s.result.ReceiveWindows = series
}

func upload(w http.ResponseWriter, r *http.Request, p transfer) {
	controller := http.NewResponseController(w)
	hardEnd := time.Now().Add(transferLimit)
	stats := receiveStats{warmup: p.warmup, result: uploadResult{TestID: p.testID, StreamID: p.streamID}}
	buf := make([]byte, blockSize)
	for {
		_ = controller.SetReadDeadline(earlier(time.Now().Add(idleTimeout), hardEnd))
		n, err := r.Body.Read(buf)
		stats.record(n, time.Now())
		if err != nil {
			stats.result.Complete = err == io.EOF
			break
		}
		if r.Context().Err() != nil {
			break
		}
	}
	// A read deadline can cancel the request context while the write side is
	// still usable. Attempt the partial acknowledgement rather than an empty 200.
	if !stats.result.Complete {
		w.Header().Set("Connection", "close")
	}
	stats.acknowledgeWindows()
	_ = controller.SetWriteDeadline(time.Now().Add(idleTimeout))
	writeJSON(w, http.StatusOK, stats.result)
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func main() {
	directory := os.Getenv("NM_DATA_DIR")
	if directory == "" {
		directory = "data"
	}
	if err := configureSQLiteTemporaryFiles(directory); err != nil {
		log.Fatal(err)
	}
	db, err := openStore(directory)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if len(os.Args) > 1 {
		if err := runAdmin(db, os.Args[1:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	cfg, err := loadTransportConfig()
	if err != nil {
		log.Fatal(err)
	}
	address := os.Getenv("NM_LISTEN")
	if address == "" {
		address = "127.0.0.1:" + cfg.port
	}
	certFile, keyFile := os.Getenv("NM_TLS_CERT"), os.Getenv("NM_TLS_KEY")
	insecure := os.Getenv("NM_INSECURE_LOOPBACK") == "1"
	proxy := os.Getenv("NM_TLS_PROXY") == "1"
	if err := validateListener(address, certFile, keyFile, insecure, proxy); err != nil {
		log.Fatal(err)
	}
	handler := newService(db, cfg, directory, !insecure)
	defer handler.stopMapIndex()
	if err := handler.resumeMapIndexes(context.Background()); err != nil {
		log.Fatal("could not resume map indexing")
	}
	server := &http.Server{
		Addr: address, Handler: handler, ReadHeaderTimeout: idleTimeout,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 * 1024,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			_ = server.Close()
		}
	}()
	log.Printf("network-mapper %s listening on %s", serverVersion, address)
	if certFile != "" {
		err = server.ListenAndServeTLS(certFile, keyFile)
	} else {
		err = server.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal("HTTP server failed")
	}
	<-shutdownDone
}
