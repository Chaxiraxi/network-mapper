package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// A deliberately tiny, locally generated upload exercises actual streaming reads.
func TestTransferWindowsIndependentStreamingAcknowledgement(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upload(w, r, transfer{testID: "synthetic", streamID: 2, warmup: 200 * time.Millisecond})
	}))
	defer server.Close()
	reader, writer := io.Pipe()
	writeDone := make(chan error, 1)
	go func() {
		_, err := writer.Write(make([]byte, 10))
		if err == nil {
			time.Sleep(300 * time.Millisecond)
			_, err = writer.Write(make([]byte, 7))
		}
		if err == nil {
			time.Sleep(2300 * time.Millisecond)
			_, err = writer.Write(make([]byte, 9))
		}
		_ = writer.CloseWithError(err)
		writeDone <- err
	}()
	response, err := server.Client().Post(server.URL, "application/octet-stream", reader)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	var result struct {
		TestID                  string `json:"testId"`
		StreamID                int    `json:"streamId"`
		Complete                bool   `json:"complete"`
		ReceivedBytes           int64  `json:"receivedBytes"`
		MeasuredBytes           int64  `json:"measuredBytes"`
		MeasuredDurationNs      int64  `json:"measuredDurationNs"`
		ReceiveWindowsAvailable bool   `json:"receiveWindowsAvailable"`
		ReceiveWindows          []struct {
			OffsetNs      int64 `json:"offsetNs"`
			DurationNs    int64 `json:"durationNs"`
			ReceivedBytes int64 `json:"receivedBytes"`
		} `json:"receiveWindows"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 || !result.Complete || result.TestID != "synthetic" || result.StreamID != 2 || result.ReceivedBytes != 26 || result.MeasuredBytes != 16 {
		t.Fatalf("legacy counters differ: %+v", result)
	}
	if !result.ReceiveWindowsAvailable || len(result.ReceiveWindows) != 3 {
		t.Fatalf("expected three observed windows including a zero: %+v", result)
	}
	var totalBytes, totalDuration int64
	for i, window := range result.ReceiveWindows {
		if window.OffsetNs != (200*time.Millisecond+time.Duration(i)*time.Second).Nanoseconds() || window.DurationNs <= 0 || window.DurationNs > int64(time.Second) {
			t.Fatalf("invalid window %d: %+v", i, window)
		}
		totalBytes += window.ReceivedBytes
		totalDuration += window.DurationNs
	}
	if result.ReceiveWindows[0].ReceivedBytes != 7 || result.ReceiveWindows[1].ReceivedBytes != 0 || result.ReceiveWindows[2].ReceivedBytes != 9 || result.ReceiveWindows[2].DurationNs >= int64(time.Second) || totalBytes != result.MeasuredBytes || totalDuration != result.MeasuredDurationNs {
		t.Fatalf("window counters must add up with observed zero and partial tail: %+v", result)
	}
}

func TestTransferWindowsIndependentBoundariesAndAvailability(t *testing.T) {
	start := time.Unix(1700000000, 0)
	before := receiveStats{warmup: 2 * time.Second}
	before.record(5, start)
	before.record(7, start.Add(time.Second))
	before.acknowledgeWindows()
	if !before.result.ReceiveWindowsAvailable || len(before.result.ReceiveWindows) != 0 || before.result.MeasuredBytes != 0 {
		t.Fatalf("pre-warmup traffic cannot invent windows: %+v", before.result)
	}
	exact := receiveStats{warmup: 2 * time.Second}
	exact.record(5, start)
	exact.record(7, start.Add(2*time.Second))
	exact.acknowledgeWindows()
	if len(exact.result.ReceiveWindows) != 1 || exact.result.ReceiveWindows[0].OffsetNs != int64(2*time.Second) || exact.result.ReceiveWindows[0].DurationNs != 0 || exact.result.ReceiveWindows[0].ReceivedBytes != 7 {
		t.Fatalf("warmup boundary bytes must remain visible even at zero elapsed duration: %+v", exact.result)
	}
	exact.record(11, start.Add(3*time.Second))
	exact.acknowledgeWindows()
	if len(exact.result.ReceiveWindows) != 1 || exact.result.ReceiveWindows[0].ReceivedBytes != 18 || exact.result.ReceiveWindows[0].DurationNs != int64(time.Second) {
		t.Fatalf("right boundary belongs to the preceding window: %+v", exact.result)
	}
	limit := receiveStats{}
	limit.record(1, start)
	limit.record(3, start.Add(transferLimit))
	limit.acknowledgeWindows()
	if !limit.result.ReceiveWindowsAvailable || len(limit.result.ReceiveWindows) != maxReceiveWindows {
		t.Fatalf("exact upper limit: %+v", limit.result)
	}
	overflow := receiveStats{}
	overflow.record(1, start)
	overflow.record(5, start.Add(transferLimit+time.Nanosecond))
	overflow.acknowledgeWindows()
	if overflow.result.ReceiveWindowsAvailable || len(overflow.result.ReceiveWindows) != 0 || overflow.result.ReceivedBytes != 6 {
		t.Fatalf("overflow must retain legacy totals but suppress an incomplete series: %+v", overflow.result)
	}
}
