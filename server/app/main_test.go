package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const testID = "99816401-03c3-437b-a8d4-65b957d03286"
const testToken = "local-test-token"

func testAPI() *api {
	return newAPI(config{token: testToken, serverID: "nuc-maison"})
}

func request(method, target string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, target, body)
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Content-Type", "application/octet-stream")
	return r
}

func uploadURL(stream int) string {
	return fmt.Sprintf("/v1/upload?testId=%s&streamId=%d&warmupMs=2000", testID, stream)
}

func TestAuthenticationAndRouting(t *testing.T) {
	a := testAPI()
	for _, auth := range []string{"", "Basic local-test-token", "Bearer wrong", "Bearer "} {
		for _, route := range []string{"/v1/ping", "/v1/capabilities", "/v1/download", "/v1/upload"} {
			r := request("GET", route, nil)
			r.Header.Set("Authorization", auth)
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), testToken) {
				t.Fatalf("authentication failed for %s: %d", route, w.Code)
			}
		}
	}
	for _, tc := range []struct {
		method, route string
		status        int
	}{
		{"GET", "/v1/ping", 204},
		{"GET", "/v1/ping/", 404},
		{"GET", "//v1/ping", 404},
		{"GET", "/v1/../v1/ping", 404},
		{"POST", "/v1/ping", 405},
	} {
		w := httptest.NewRecorder()
		a.ServeHTTP(w, request(tc.method, tc.route, nil))
		if w.Code != tc.status || w.Header().Get("Location") != "" {
			t.Fatalf("%s %s: %d", tc.method, tc.route, w.Code)
		}
		if tc.status == 204 && w.Body.Len() != 0 {
			t.Fatal("ping has a body")
		}
	}
	a.basePath = "/network"
	w := httptest.NewRecorder()
	a.ServeHTTP(w, request("GET", "/network/v1/capabilities", nil))
	var capabilities struct {
		APIVersion, MaxParallelStreams, MaxDurationMs int
		ServerID, ServerVersion                       string
		StreamingUpload                               bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &capabilities); err != nil {
		t.Fatal(err)
	}
	if w.Code != 200 || w.Body.Len() >= 65536 || capabilities.APIVersion != 1 || capabilities.MaxParallelStreams < 4 || capabilities.MaxDurationMs < 10000 || !capabilities.StreamingUpload || capabilities.ServerID != "nuc-maison" || capabilities.ServerVersion != serverVersion {
		t.Fatalf("invalid capabilities: %+v", capabilities)
	}
}

func TestTransferValidation(t *testing.T) {
	for _, query := range []string{
		"", "testId=invalid&streamId=0&warmupMs=2000",
		"testId=" + testID + "&streamId=4&warmupMs=2000",
		"testId=" + testID + "&streamId=-1&warmupMs=2000",
		"testId=" + testID + "&streamId=0&streamId=1&warmupMs=2000",
		"testId=" + testID + "&streamId=0&warmupMs=-1",
		"testId=" + testID + "&streamId=0&warmupMs=10001",
		"testId=" + testID + "&streamId=0&warmupMs=2&warmupMs=3",
		"testId=" + testID + "&streamId=0&warmupMs=99999999999999999999",
		"testId=" + testID + "&streamId=0&warmupMs=%zz",
	} {
		w := httptest.NewRecorder()
		testAPI().ServeHTTP(w, request("POST", "/v1/upload?"+query, nil))
		if w.Code != 400 {
			t.Fatalf("expected 400 for %q, got %d", query, w.Code)
		}
	}
	for _, duration := range []string{"0", "10001", "-1", "", "NaN"} {
		w := httptest.NewRecorder()
		testAPI().ServeHTTP(w, request("GET", "/v1/download?testId="+testID+"&streamId=0&durationMs="+duration, nil))
		if w.Code != 400 {
			t.Fatalf("invalid duration accepted: %q", duration)
		}
	}
	for _, header := range []string{"Content-Encoding", "Content-Type"} {
		r := request("POST", uploadURL(0), strings.NewReader("payload"))
		r.Header.Set(header, "gzip")
		w := httptest.NewRecorder()
		testAPI().ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("invalid %s accepted", header)
		}
	}
}

func TestMonotonicCountersAndPauses(t *testing.T) {
	start := time.Now()
	s := receiveStats{warmup: 2 * time.Second}
	s.record(100, start)
	s.record(200, start.Add(time.Second))
	s.record(300, start.Add(3*time.Second))
	s.record(400, start.Add(10*time.Second))
	// A delayed EOF contains no bytes and must not extend either duration.
	s.record(0, start.Add(12*time.Second))
	if s.result.ReceivedBytes != 1000 || s.result.MeasuredBytes != 700 || s.result.ReceiveDurationNs != int64(10*time.Second) || s.result.MeasuredDurationNs != int64(8*time.Second) {
		t.Fatalf("wrong counters: %+v", s.result)
	}
	for _, warmup := range []time.Duration{0, 2 * time.Second, 10 * time.Second} {
		s := receiveStats{warmup: warmup}
		s.record(15, start)
		s.record(30, start.Add(time.Second))
		if s.result.MeasuredBytes > s.result.ReceivedBytes || s.result.MeasuredDurationNs > s.result.ReceiveDurationNs || s.result.MeasuredDurationNs < 0 {
			t.Fatalf("inconsistent counters: %+v", s.result)
		}
		if warmup > time.Second && (s.result.MeasuredBytes != 0 || s.result.MeasuredDurationNs != 0) {
			t.Fatal("short upload has a sustained window")
		}
	}
}

type brokenBody struct{ done bool }

func (b *brokenBody) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.ErrUnexpectedEOF
	}
	b.done = true
	return copy(p, "partial-data"), nil
}

func TestIncompleteUpload(t *testing.T) {
	w := httptest.NewRecorder()
	testAPI().ServeHTTP(w, request("POST", uploadURL(2), &brokenBody{}))
	var result uploadResult
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Complete || result.ReceivedBytes != 12 || result.StreamID != 2 || result.TestID != testID {
		t.Fatalf("bad partial acknowledgement: %+v", result)
	}
}

func newClientRequest(method, target string, body io.Reader) *http.Request {
	r, err := http.NewRequest(method, target, body)
	if err != nil {
		panic(err)
	}
	r.Header.Set("Authorization", "Bearer "+testToken)
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("Accept-Encoding", "identity")
	return r
}

func awaitSlots(t *testing.T, a *api, count int) {
	t.Helper()
	end := time.Now().Add(2 * time.Second)
	for time.Now().Before(end) {
		if len(a.slots) == count {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("expected %d active transfers, got %d", count, len(a.slots))
}

func TestFourChunkedUploadsLeavePingAvailable(t *testing.T) {
	a := testAPI()
	srv := httptest.NewServer(a)
	defer srv.Close()
	client := &http.Client{Timeout: 4 * time.Second}
	writers := make([]*io.PipeWriter, 4)
	done := make(chan error, 4)
	for i := range writers {
		reader, writer := io.Pipe()
		writers[i] = writer
		defer writer.Close()
		go func(stream int) {
			res, err := client.Do(newClientRequest("POST", srv.URL+uploadURL(stream), reader))
			if err != nil {
				done <- err
				return
			}
			defer res.Body.Close()
			var ack uploadResult
			err = json.NewDecoder(res.Body).Decode(&ack)
			if err == nil && (res.StatusCode != 200 || !ack.Complete || ack.ReceivedBytes != 7 || ack.StreamID != stream || ack.TestID != testID) {
				err = fmt.Errorf("invalid acknowledgement: %+v", ack)
			}
			done <- err
		}(i)
		if _, err := writer.Write([]byte("payload")); err != nil {
			t.Fatal(err)
		}
	}
	awaitSlots(t, a, 4)
	for route, status := range map[string]int{"/v1/ping": 204, "/v1/capabilities": 200, "/v1/download?testId=" + testID + "&streamId=0&durationMs=100": 429} {
		res, err := client.Do(newClientRequest("GET", srv.URL+route, nil))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s: expected %d, got %d", route, status, res.StatusCode)
		}
	}
	for _, writer := range writers {
		writer.Close()
	}
	for range writers {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	awaitSlots(t, a, 0)
}

func TestDownloadStreamingEntropyAndCancellation(t *testing.T) {
	a := testAPI()
	srv := httptest.NewServer(a)
	defer srv.Close()
	start := time.Now()
	res, err := srv.Client().Do(newClientRequest("GET", srv.URL+"/v1/download?testId="+testID+"&streamId=3&durationMs=10000", nil))
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256*1024)
	if _, err := io.ReadFull(res.Body, buf); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second || res.ContentLength != -1 || res.Header.Get("Content-Encoding") != "" || res.Header.Get("X-Test-Id") != testID || res.Header.Get("X-Stream-Id") != "3" {
		t.Fatal("download was buffered, encoded, or has incorrect identity")
	}
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	gz.Write(buf)
	gz.Close()
	if compressed.Len() < len(buf)*99/100 {
		t.Fatal("download is compressible")
	}
	res.Body.Close()
	awaitSlots(t, a, 0)
}

func TestStreamingUploadIncludesPausesAndExcludesEOFDelay(t *testing.T) {
	srv := httptest.NewServer(testAPI())
	defer srv.Close()
	reader, writer := io.Pipe()
	go func() {
		defer writer.Close()
		writer.Write(bytes.Repeat([]byte{1}, 4096))
		time.Sleep(150 * time.Millisecond)
		writer.Write(bytes.Repeat([]byte{2}, 4096))
		time.Sleep(150 * time.Millisecond)
		writer.Write(bytes.Repeat([]byte{3}, 4096))
		time.Sleep(300 * time.Millisecond)
	}()
	res, err := srv.Client().Do(newClientRequest("POST", srv.URL+strings.Replace(uploadURL(1), "warmupMs=2000", "warmupMs=50", 1), reader))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var ack uploadResult
	if err := json.NewDecoder(res.Body).Decode(&ack); err != nil {
		t.Fatal(err)
	}
	if !ack.Complete || ack.ReceivedBytes != 12288 || ack.MeasuredBytes != 8192 || ack.ReceiveDurationNs < int64(250*time.Millisecond) || ack.ReceiveDurationNs > int64(500*time.Millisecond) || ack.MeasuredDurationNs != ack.ReceiveDurationNs-int64(50*time.Millisecond) {
		t.Fatalf("incorrect progressive upload accounting: %+v", ack)
	}
}

func TestUploadDisconnectAndIdleTimeoutReleaseCapacity(t *testing.T) {
	for _, disconnect := range []bool{true, false} {
		t.Run(fmt.Sprintf("disconnect=%t", disconnect), func(t *testing.T) {
			a := testAPI()
			srv := httptest.NewServer(a)
			defer srv.Close()
			conn, err := net.DialTimeout("tcp", strings.TrimPrefix(srv.URL, "http://"), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(7 * time.Second))
			_, err = fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: localhost\r\nAuthorization: Bearer %s\r\nContent-Type: application/octet-stream\r\nTransfer-Encoding: chunked\r\n\r\n4\r\ndata\r\n", uploadURL(0), testToken)
			if err != nil {
				t.Fatal(err)
			}
			awaitSlots(t, a, 1)
			if disconnect {
				conn.Close()
			} else {
				start := time.Now()
				body, err := io.ReadAll(conn)
				if err != nil {
					t.Fatalf("idle upload was not closed: %v", err)
				}
				if elapsed := time.Since(start); elapsed < 4*time.Second || elapsed > 6*time.Second {
					t.Fatalf("unexpected idle timeout: %s", elapsed)
				}
				if !bytes.Contains(body, []byte(`"complete":false`)) {
					t.Fatal("unfinished upload has no partial acknowledgement")
				}
			}
			awaitSlots(t, a, 0)
		})
	}
}

func TestConfigurationFailsClosed(t *testing.T) {
	t.Setenv("BEARER_TOKEN", "")
	t.Setenv("SERVER_ID", "nuc-maison")
	if _, err := loadConfig(); err == nil {
		t.Fatal("empty bearer accepted")
	}
	t.Setenv("BEARER_TOKEN", testToken)
	t.Setenv("PORT", "8080")
	for _, prefix := range []string{"/network/", "/", ""} {
		t.Setenv("BASE_PATH", prefix)
		if _, err := loadConfig(); err != nil {
			t.Fatal(err)
		}
	}
	for _, prefix := range []string{"network", "/../network", "/network?token=secret", "/network#fragment", "/network%2Fhidden"} {
		t.Setenv("BASE_PATH", prefix)
		if _, err := loadConfig(); err == nil {
			t.Fatalf("invalid prefix accepted: %s", prefix)
		}
	}
}
