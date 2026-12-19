package ookla

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

func sanitizeHuman(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func resultColumns(result Result) ([]string, []string) {
	header := []string{"server name", "server id", "idle latency", "idle jitter", "packet loss", "download", "upload", "download bytes", "upload bytes", "result id", "download server count"}
	loss := "N/A"
	if result.PacketLoss != nil {
		loss = strconv.FormatFloat(*result.PacketLoss, 'f', -1, 64)
	}
	// This package currently runs a single selected native endpoint. Connection
	// width is not the native download server-vector count.
	serverCount := 1
	record := []string{
		result.Server.Name, strconv.FormatInt(result.Server.ID, 10),
		strconv.FormatFloat(result.Ping.Latency, 'f', -1, 64), strconv.FormatFloat(result.Ping.Jitter, 'f', -1, 64), loss,
		strconv.FormatInt(result.Download.Bandwidth, 10), strconv.FormatInt(result.Upload.Bandwidth, 10),
		strconv.FormatInt(result.Download.Bytes, 10), strconv.FormatInt(result.Upload.Bytes, 10),
		result.Result.ID, strconv.Itoa(serverCount),
	}
	if result.Download.Latency != nil || result.Upload.Latency != nil {
		header = append(header, "download latency", "download latency jitter", "download latency low", "download latency high",
			"upload latency", "upload latency jitter", "upload latency low", "upload latency high")
		for _, latency := range []*LatencyStats{result.Download.Latency, result.Upload.Latency} {
			if latency == nil {
				record = append(record, "", "", "", "")
				continue
			}
			record = append(record,
				strconv.FormatFloat(latency.IQM, 'f', -1, 64), strconv.FormatFloat(latency.Jitter, 'f', -1, 64),
				strconv.FormatFloat(latency.Low, 'f', -1, 64), strconv.FormatFloat(latency.High, 'f', -1, 64))
		}
	}
	header = append(header, "idle latency low", "idle latency high")
	record = append(record, strconv.FormatFloat(result.Ping.Low, 'f', -1, 64), strconv.FormatFloat(result.Ping.High, 'f', -1, 64))
	return header, record
}

func formatSpeed(bytesPerSecond int64, unit string, precision int) (string, error) {
	if bytesPerSecond < 0 {
		return "", errors.New("bandwidth cannot be negative")
	}
	type scale struct {
		name     string
		divisor  float64
		bits     bool
		binary   bool
		explicit bool
	}
	scales := []scale{
		{"bps", 1, true, false, true}, {"kbps", 1000, true, false, true}, {"Mbps", 1000 * 1000, true, false, true}, {"Gbps", 1000 * 1000 * 1000, true, false, true},
		{"B/s", 1, false, false, true}, {"kB/s", 1000, false, false, true}, {"MB/s", 1000 * 1000, false, false, true}, {"GB/s", 1000 * 1000 * 1000, false, false, true},
		{"kibps", 1024, true, true, true}, {"Mibps", 1024 * 1024, true, true, true}, {"Gibps", 1024 * 1024 * 1024, true, true, true},
		{"kiB/s", 1024, false, true, true}, {"MiB/s", 1024 * 1024, false, true, true}, {"GiB/s", 1024 * 1024 * 1024, false, true, true},
		{"auto-decimal-bits", 1000, true, false, false}, {"auto-decimal-bytes", 1000, false, false, false},
		{"auto-binary-bits", 1024, true, true, false}, {"auto-binary-bytes", 1024, false, true, false},
	}
	var selected *scale
	for i := range scales {
		if scales[i].name == unit {
			selected = &scales[i]
			break
		}
	}
	if selected == nil {
		return "", fmt.Errorf("unsupported unit %q", unit)
	}
	value := float64(bytesPerSecond)
	if selected.bits {
		value *= 8
	}
	name := selected.name
	divisor := selected.divisor
	if !selected.explicit {
		names := []string{"B/s", "kB/s", "MB/s", "GB/s"}
		if selected.bits {
			names = []string{"bps", "kbps", "Mbps", "Gbps"}
		}
		if selected.binary {
			if selected.bits {
				names = []string{"bps", "kibps", "Mibps", "Gibps"}
			} else {
				names = []string{"B/s", "kiB/s", "MiB/s", "GiB/s"}
			}
		}
		divisor = 1
		index := 0
		for index+1 < len(names) && value >= divisor*selected.divisor {
			divisor *= selected.divisor
			index++
		}
		name = names[index]
	}
	if math.IsInf(value/divisor, 0) || math.IsNaN(value/divisor) {
		return "", errors.New("bandwidth cannot be formatted")
	}
	return fmt.Sprintf("%.*f %s", precision, value/divisor, name), nil
}

func renderResult(writer *output.Writer, result Result, unit string, precision int, outputHeader bool) error {
	switch writer.Format {
	case output.Human:
		download, err := formatSpeed(result.Download.Bandwidth, unit, precision)
		if err != nil {
			return err
		}
		upload, err := formatSpeed(result.Upload.Bandwidth, unit, precision)
		if err != nil {
			return err
		}
		lines := []string{
			fmt.Sprintf("Server: %s — %s, %s (id: %d)", sanitizeHuman(result.Server.Name), sanitizeHuman(result.Server.Location), sanitizeHuman(result.Server.Country), result.Server.ID),
			fmt.Sprintf("ISP: %s", sanitizeHuman(result.ISP)),
			fmt.Sprintf("Idle Latency: %.3f ms (jitter: %.3f ms, low: %.3f ms, high: %.3f ms)", result.Ping.Latency, result.Ping.Jitter, result.Ping.Low, result.Ping.High),
			fmt.Sprintf("Download: %s (%d bytes)", download, result.Download.Bytes),
			fmt.Sprintf("Upload: %s (%d bytes)", upload, result.Upload.Bytes),
		}
		if result.Download.Latency != nil {
			latency := result.Download.Latency
			lines = append(lines, fmt.Sprintf("Download Latency: %.3f ms (jitter: %.3f ms, low: %.3f ms, high: %.3f ms)", latency.IQM, latency.Jitter, latency.Low, latency.High))
		}
		if result.Upload.Latency != nil {
			latency := result.Upload.Latency
			lines = append(lines, fmt.Sprintf("Upload Latency: %.3f ms (jitter: %.3f ms, low: %.3f ms, high: %.3f ms)", latency.IQM, latency.Jitter, latency.Low, latency.High))
		}
		if result.LoadedUDPStatus != "" {
			lines = append(lines, "Loaded UDP Latency: "+sanitizeHuman(result.LoadedUDPStatus))
		}
		if result.PacketLoss == nil {
			lines = append(lines, "Packet Loss: Not available.")
		} else {
			lines = append(lines, fmt.Sprintf("Packet Loss: %.2f%%", *result.PacketLoss))
		}
		if result.Result.URL != "" {
			lines = append(lines, "Result URL: "+sanitizeHuman(result.Result.URL))
		}
		return writer.Human(lines...)
	case output.CSV, output.TSV:
		header, record := resultColumns(result)
		if outputHeader {
			if err := writeNativeDelimitedRow(writer.Out, writer.Format, header); err != nil {
				return err
			}
		}
		return writeNativeDelimitedRow(writer.Out, writer.Format, record)
	case output.JSON, output.JSONPretty:
		if result.Timestamp == "" {
			result.Timestamp = time.Now().UTC().Format(nativeTimestampLayout)
		}
		return writeNativeJSON(writer.Out, nativeResultModel(result), writer.Format == output.JSONPretty)
	case output.JSONL:
		return writeNativeResult(writer.Out, result)
	default:
		return writer.Result(nativeResultModel(result))
	}
}

func validUnit(unit string) bool {
	_, err := formatSpeed(1, unit, 2)
	return err == nil
}
