package main

import (
	"encoding/json"
	"fmt"
	"testing"
)

// Build the documented wire format independently of the production serializer.
func independentLocalizedPhase(t *testing.T, direction string) map[string]any {
	t.Helper()
	const testID = "a1010000-0000-4000-8000-000000000001"
	flows := make([]any, 0, 2)
	for id := int64(0); id < 2; id++ {
		origin := int64(10_000_000_000) + id*100_000_000
		secondBytes := int64(125000) + id*250000
		rows := []any{
			map[string]any{"offsetNs": int64(2_000_000_000), "durationNs": int64(1_000_000_000), "receivedBytes": int64(0)},
			map[string]any{"offsetNs": int64(3_000_000_000), "durationNs": int64(1_000_000_000), "receivedBytes": secondBytes},
		}
		flow := map[string]any{"streamId": id, "complete": true, "bytes": secondBytes + 1000,
			"measuredBytes": secondBytes, "measuredDurationNs": int64(2_000_000_000), "receiveWindows": rows}
		if direction == "download" {
			flow["receiveWindowSource"] = "android"
			flow["receiveStartElapsedNs"] = origin
			flow["lastReceiveElapsedNs"] = origin + 4_000_000_000
			flow["receiveObservedUntilElapsedNs"] = origin + 4_000_000_000
		} else {
			flow["receiveWindowSource"] = "nuc"
			flow["firstSendElapsedNs"] = origin
			flow["lastSendElapsedNs"] = origin + 4_000_000_000
			flow["uploadAckElapsedNs"] = origin + 4_100_000_000
			flow["sentBytes"] = secondBytes + 1000
			flow["server"] = map[string]any{"testId": testID, "streamId": id, "complete": true,
				"receivedBytes": secondBytes + 1000, "measuredBytes": secondBytes,
				"receiveDurationNs": int64(4_000_000_000), "measuredDurationNs": int64(2_000_000_000)}
		}
		flows = append(flows, flow)
	}
	localized := make([]any, 0, 2)
	for index := int64(0); index < 2; index++ {
		first := int64(12_000_000_000) + index*1_000_000_000
		last := first + 1_100_000_000
		extra := int64(0)
		if direction == "upload" {
			last += 100_000_000
			extra = 50_000_000
		}
		parts := []any{}
		for id := int64(0); id < 2; id++ {
			start := first + id*100_000_000 + extra
			parts = append(parts, map[string]any{"streamId": id, "windowIndex": index,
				"startElapsedNanos": start, "endElapsedNanos": start + 1_000_000_000})
		}
		bytes := int64(0)
		if index == 1 {
			bytes = 500000
		}
		localized = append(localized, map[string]any{"startElapsedNanos": first, "endElapsedNanos": last,
			"latitude": 46.8, "longitude": 6.6, "accuracyMeters": 3, "receivedBytes": bytes, "streamCount": 2, "flows": parts})
	}
	value := map[string]any{"testId": testID, "direction": direction, "complete": true, "startElapsedMs": int64(10000),
		"endElapsedMs": int64(15000), "parallelStreams": 2, "warmupMs": 2000, "flows": flows, "localizedWindows": localized}
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeObject(string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestQualityWindowsIndependentProofAndNoFallback(t *testing.T) {
	for _, direction := range []string{"download", "upload"} {
		t.Run(direction, func(t *testing.T) {
			event := independentLocalizedPhase(t, direction)
			var archive qualityArchiveData
			archive.read("throughput", 15000, event)
			got := archive.windows()
			if len(got) != 2 || got[0].value != 0 || got[1].value != 4 || !got[0].localized || !got[1].localized {
				t.Fatalf("shifted flows and observed zero: %+v", got)
			}
			archive.read("throughput", 15000, event)
			if n := len(archive.windows()); n != 2 {
				t.Fatalf("repeated phase must not duplicate windows: %d", n)
			}
			for _, variant := range []string{"empty", "interrupted", "bad-bytes", "bad-reference", "no-counter", "missing-accuracy", "zero-accuracy", "late-ack", "unavailable-ack"} {
				t.Run(variant, func(t *testing.T) {
					broken := independentLocalizedPhase(t, direction)
					windows := broken["localizedWindows"].([]any)
					flows := broken["flows"].([]any)
					switch variant {
					case "empty":
						broken["localizedWindows"] = []any{}
					case "interrupted":
						broken["complete"] = false
					case "bad-bytes":
						windows[0].(map[string]any)["receivedBytes"] = int64(1)
						broken["localizedWindows"] = windows[:1]
					case "bad-reference":
						windows[0].(map[string]any)["flows"].([]any)[0].(map[string]any)["windowIndex"] = int64(9)
						broken["localizedWindows"] = windows[:1]
					case "no-counter":
						delete(flows[0].(map[string]any), "receiveWindows")
					case "missing-accuracy":
						delete(windows[0].(map[string]any), "accuracyMeters")
						broken["localizedWindows"] = windows[:1]
					case "zero-accuracy":
						windows[0].(map[string]any)["accuracyMeters"] = 0
						broken["localizedWindows"] = windows[:1]
					case "unavailable-ack":
						if direction == "download" {
							t.Skip("ACK applies only to upload")
						}
						flows[0].(map[string]any)["server"].(map[string]any)["receiveWindowsAvailable"] = false
					case "late-ack":
						if direction == "download" {
							t.Skip("ACK applies only to upload")
						}
						flows[0].(map[string]any)["uploadAckElapsedNs"] = int64(15_200_000_000)
						broken["endElapsedMs"] = int64(16000)
					}
					var candidate qualityArchiveData
					candidate.read("throughput", 16000, broken)
					if got := candidate.windows(); len(got) != 0 {
						t.Fatal(fmt.Sprintf("%s must not fall back to aggregate or accept invalid proof: %+v", variant, got))
					}
				})
			}
		})
	}
}
