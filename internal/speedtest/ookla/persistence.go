package ookla

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func deviceIDFromMAC(mac []byte) string {
	macText := ""
	if len(mac) == 6 {
		macText = fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
	}
	// STATIC: acquisition failure hashes the empty string, not random/config data.
	digest := sha256.Sum256([]byte(macText))
	return hex.EncodeToString(digest[:])
}

type persistenceState struct {
	ID        string `json:"id"`
	URL       string `json:"url,omitempty"`
	Persisted bool   `json:"persisted"`
}
