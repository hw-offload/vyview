package fast

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	shared "github.com/hw-offload/vyview/internal/speedtest/output"
)

func writeEvent(writer *shared.Writer, eventType, phase string, value any) error {
	if writer.Format != shared.JSONL {
		return nil
	}
	event := map[string]json.RawMessage{
		"type":           jsonString(eventType),
		"schema_version": jsonString(schemaVersion),
		"timestamp":      jsonString(time.Now().UTC().Format(time.RFC3339Nano)),
	}
	if phase != "" {
		event["phase"] = jsonString(phase)
	}
	if eventType == "result" || eventType == "targets" {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		event[eventType] = encoded
	} else if value != nil {
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			return errors.New("JSONL event payload must be an object")
		}
		for name, field := range fields {
			if _, reserved := event[name]; reserved {
				return fmt.Errorf("JSONL event payload uses reserved field %q", name)
			}
			event[name] = field
		}
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	count, err := writer.Out.Write(encoded)
	if err == nil && count != len(encoded) {
		return io.ErrShortWrite
	}
	return err
}

func jsonString(value string) json.RawMessage {
	encoded, _ := json.Marshal(value)
	return encoded
}

func formatSpeed(bitsPerSecond float64) string {
	value := bitsPerSecond / 1e3
	unit := "Kbps"
	if bitsPerSecond >= 995e6 {
		value = bitsPerSecond / 1e9
		unit = "Gbps"
	} else if bitsPerSecond >= 1e6 {
		value = bitsPerSecond / 1e6
		unit = "Mbps"
	}
	if value < 9.95 {
		return fmt.Sprintf("%.1f %s", value, unit)
	}
	if value < 100 {
		return fmt.Sprintf("%.0f %s", math.Round(value), unit)
	}
	return fmt.Sprintf("%.0f %s", math.Round(value/10)*10, unit)
}
