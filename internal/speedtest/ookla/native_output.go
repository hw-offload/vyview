package ookla

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

const nativeTimestampLayout = "2006-01-02T15:04:05Z"

type fixed3 float64

func (value fixed3) MarshalJSON() ([]byte, error) {
	return []byte(strconv.FormatFloat(float64(value), 'f', 3, 64)), nil
}

type nativePingResult struct {
	Jitter  fixed3 `json:"jitter"`
	Latency fixed3 `json:"latency"`
	Low     fixed3 `json:"low"`
	High    fixed3 `json:"high"`
}

type nativeLoadedLatency struct {
	IQM    fixed3 `json:"iqm"`
	Low    fixed3 `json:"low"`
	High   fixed3 `json:"high"`
	Jitter fixed3 `json:"jitter"`
}

type nativeTransferResult struct {
	Bandwidth int64                `json:"bandwidth"`
	Bytes     int64                `json:"bytes"`
	Elapsed   int64                `json:"elapsed"`
	Latency   *nativeLoadedLatency `json:"latency,omitempty"`
}

type nativeResult struct {
	Type       string               `json:"type"`
	Timestamp  string               `json:"timestamp"`
	Ping       nativePingResult     `json:"ping"`
	Download   nativeTransferResult `json:"download"`
	Upload     nativeTransferResult `json:"upload"`
	PacketLoss *float64             `json:"packetLoss,omitempty"`
	Selection  *selectionDetails    `json:"serverSelection,omitempty"`
	ISP        string               `json:"isp"`
	Interface  *InterfaceInfo       `json:"interface,omitempty"`
	Server     Server               `json:"server"`
	Result     persistenceState     `json:"result"`
}

type nativePingProgress struct {
	Jitter   fixed3 `json:"jitter"`
	Latency  fixed3 `json:"latency"`
	Progress fixed3 `json:"progress"`
}

type nativeLoadedProgress struct {
	IQM fixed3 `json:"iqm"`
}

type nativeTransferProgress struct {
	Bandwidth int64                 `json:"bandwidth"`
	Bytes     int64                 `json:"bytes"`
	Elapsed   int64                 `json:"elapsed"`
	Latency   *nativeLoadedProgress `json:"latency,omitempty"`
	Progress  fixed3                `json:"progress"`
}

func nativeLatency(stats *LatencyStats) *nativeLoadedLatency {
	if stats == nil {
		return nil
	}
	return &nativeLoadedLatency{IQM: fixed3(stats.IQM), Low: fixed3(stats.Low), High: fixed3(stats.High), Jitter: fixed3(stats.Jitter)}
}

func nativeTransfer(result transferResult) nativeTransferResult {
	return nativeTransferResult{Bandwidth: result.Bandwidth, Bytes: result.Bytes, Elapsed: result.Elapsed, Latency: nativeLatency(result.Latency)}
}

func nativeResultModel(result Result) nativeResult {
	return nativeResult{
		Type: "result", Timestamp: result.Timestamp,
		Ping:     nativePingResult{Jitter: fixed3(result.Ping.Jitter), Latency: fixed3(result.Ping.Latency), Low: fixed3(result.Ping.Low), High: fixed3(result.Ping.High)},
		Download: nativeTransfer(result.Download), Upload: nativeTransfer(result.Upload),
		PacketLoss: result.PacketLoss, Selection: result.Selection, ISP: result.ISP,
		Interface: result.Interface, Server: result.Server, Result: result.Result,
	}
}

func marshalNativeJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func writeNativeJSON(out io.Writer, value any, pretty bool) error {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if pretty {
		encoder.SetIndent("", "  ")
	}
	if err := encoder.Encode(value); err != nil {
		return err
	}
	_, err := writeFull(out, buf.Bytes())
	return err
}

// writeNativeEvent preserves native top-level fields rather than using the
// shared generic {type,time,phase,data} event envelope.
func writeNativeEvent(out io.Writer, eventType, timestamp string, value any) error {
	payload, err := marshalNativeJSON(value)
	if err != nil {
		return err
	}
	if len(payload) < 2 || payload[0] != '{' {
		return fmt.Errorf("native %s event must be a JSON object", eventType)
	}
	typeJSON, err := marshalNativeJSON(eventType)
	if err != nil {
		return err
	}
	timestampJSON, err := marshalNativeJSON(timestamp)
	if err != nil {
		return err
	}
	var line bytes.Buffer
	line.WriteString(`{"type":`)
	line.Write(typeJSON)
	line.WriteString(`,"timestamp":`)
	line.Write(timestampJSON)
	if eventType == "testStart" || eventType == "result" {
		if len(payload) > 2 {
			line.WriteByte(',')
			line.Write(payload[1 : len(payload)-1])
		}
	} else {
		line.WriteByte(',')
		line.Write(typeJSON)
		line.WriteByte(':')
		line.Write(payload)
	}
	line.WriteString("}\n")
	_, err = writeFull(out, line.Bytes())
	return err
}

func writeNativeProgressEvent(out io.Writer, eventType string, value any) error {
	timestamp := time.Now().UTC().Format(nativeTimestampLayout)
	switch eventType {
	case "ping":
		progress, ok := value.(pingProgress)
		if !ok {
			return fmt.Errorf("native ping event requires pingProgress, got %T", value)
		}
		return writeNativeEvent(out, eventType, timestamp, nativePingProgress{Jitter: fixed3(progress.Jitter), Latency: fixed3(progress.Latency), Progress: fixed3(progress.Progress)})
	case "download", "upload":
		progress, ok := value.(transferProgressModel)
		if !ok {
			return fmt.Errorf("native %s event requires transferProgressModel, got %T", eventType, value)
		}
		var latency *nativeLoadedProgress
		if progress.Latency != nil {
			latency = &nativeLoadedProgress{IQM: fixed3(progress.Latency.IQM)}
		}
		return writeNativeEvent(out, eventType, timestamp, nativeTransferProgress{
			Bandwidth: progress.Bandwidth, Bytes: progress.Bytes, Elapsed: progress.Elapsed,
			Latency: latency, Progress: fixed3(progress.Progress),
		})
	default:
		return writeNativeEvent(out, eventType, timestamp, value)
	}
}

func writeNativeResult(out io.Writer, result Result) error {
	if result.Timestamp == "" {
		result.Timestamp = time.Now().UTC().Format(nativeTimestampLayout)
	}
	return writeNativeJSON(out, nativeResultModel(result), false)
}

func writeNativeDelimitedRow(out io.Writer, format output.Format, fields []string) error {
	var row string
	switch format {
	case output.CSV:
		// STATIC: native CSV has a space before both boundary quotes and uses
		// quote-comma-quote separators without inventing generic CSV escaping.
		row = " \"" + strings.Join(fields, "\",\"") + " \"\n"
	case output.TSV:
		row = strings.Join(fields, "\t") + "\n"
	default:
		return fmt.Errorf("native delimited output requested for %q", format)
	}
	_, err := io.WriteString(out, row)
	return err
}
