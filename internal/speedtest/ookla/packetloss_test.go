package ookla

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"
)

func TestLossAndRecvGrammars(t *testing.T) {
	uuid := "01234567-89AB-4CDE-8F01-23456789ABCD"
	loss, err := formatLoss(1000000, 12, uuid, nil)
	if err != nil || string(loss) != "LOSS 1000000 12 "+uuid+"\n" {
		t.Fatalf("four-field LOSS = %q, %v", loss, err)
	}
	timestamp := int64(40961174524)
	loss, err = formatLoss(2147483647, 1234567890, uuid, &timestamp)
	if err != nil || !strings.HasSuffix(string(loss), " 40961174524\n") {
		t.Fatalf("five-field LOSS = %q, %v", loss, err)
	}
	if _, err := formatLoss(1, -1, uuid, nil); err == nil {
		t.Fatal("accepted negative sequence")
	}
	snapshot, err := parsePLoss([]byte("PLOSS 90\n"))
	if err != nil || snapshot.Received != 90 || snapshot.Dupes != -1 || snapshot.MaxID != -1 {
		t.Fatalf("one-value PLOSS = %+v, %v", snapshot, err)
	}
	snapshot, err = parsePLoss([]byte("PLOSS 90 2 99"))
	if err != nil || snapshot.Received != 90 || snapshot.Dupes != 2 || snapshot.MaxID != 99 {
		t.Fatalf("three-value PLOSS = %+v, %v", snapshot, err)
	}
	for _, invalid := range []string{"PLOSS", "PLOSS 1 2", "PLOSS 1 2 x", "NOPE 1"} {
		if _, err := parsePLoss([]byte(invalid)); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	sequence, echoed, received, maxID, dupes, err := parseRecv([]byte("RECV 12 40961174524 [90 99 2]\n"))
	if err != nil || sequence != 12 || echoed != timestamp || received != 90 || maxID != 99 || dupes != 2 {
		t.Fatalf("RECV = %d %d %d %d %d, %v", sequence, echoed, received, maxID, dupes, err)
	}
	if _, _, _, _, _, err := parseRecv([]byte("RECV 1 2 [3 4]")); err == nil {
		t.Fatal("accepted short RECV")
	}
}

func TestPacketLossFormula(t *testing.T) {
	for _, test := range []struct {
		name                  string
		sent, received, maxID int64
		progress, want        float64
	}{
		{"final interior", 100, 90, 99, 1, 10},
		{"final trailing", 100, 95, 94, 1, 5},
		{"intermediate excludes tail", 100, 95, 94, 0.5, 0},
		{"duplicates clamp", 100, 110, 99, 1, 0},
		{"received zero unavailable", 100, 0, 99, 1, -1},
		{"sent zero unavailable", 0, 10, 99, 1, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := packetLossPercentage(test.sent, test.received, 1000, test.maxID, test.progress); got != test.want {
				t.Fatalf("loss = %v, want %v", got, test.want)
			}
		})
	}
}

func TestPacketLossMaxIDOverflowIsUnavailable(t *testing.T) {
	if got := packetLossPercentage(100, 90, 0, math.MaxInt64, 0.5); got != -1 {
		t.Fatalf("overflowing maxId loss = %v, want unavailable", got)
	}
	if got := packetLossPercentage(100, 90, 0, math.MaxInt64, 1); got != 10 {
		t.Fatalf("final sent denominator changed by maxId: %v", got)
	}
}

func TestLoadedUDPIsRejectedWithoutTouchingPacketLoss(t *testing.T) {
	session, err := startPacketLoss(context.Background(), Server{}, nil, time.Second, time.Millisecond, true, nil, nil)
	if err == nil || session != nil || !strings.Contains(err.Error(), "independent loaded UDP") {
		t.Fatalf("loaded UDP session=%v error=%v", session, err)
	}
}
