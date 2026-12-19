package mlab

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/hw-offload/vyview/internal/speedtest/output"
)

var csvHeader = []string{
	"schema_version", "profile", "provider", "protocol", "protocol_version", "transport",
	"client_name", "client_version", "go_version", "ndt7_client_go_version",
	"discovery_mode", "selected_hostname", "selected_city", "selected_country",
	"started_at", "ended_at", "direction", "status", "uuid",
	"throughput_mbps", "throughput_source", "measurement_plane", "elapsed_us", "bytes",
	"min_rtt_ms", "smoothed_rtt_ms", "retransmission_percent",
	"packet_loss_supported", "warnings", "errors", "raw_data_public", "archive_availability",
}

func renderResult(writer *output.Writer, result *Result) error {
	switch writer.Format {
	case output.Human:
		return renderHuman(writer, result)
	case output.CSV:
		return renderCSV(writer, result)
	default:
		return writer.Result(result)
	}
}

func renderHuman(writer *output.Writer, result *Result) error {
	lines := []string{
		"Provider: mlab",
		fmt.Sprintf("Protocol: NDT7 %s over WSS (%s)", result.Protocol.SpecVersion, result.Protocol.Subprotocol),
		fmt.Sprintf("Client: %s/%s; ndt7-client-go/%s; %s", result.Client.Name, result.Client.Version, result.Client.NDT7ClientGoVersion, result.Client.GoVersion),
		"Status: " + result.Status,
		"Discovery: " + result.Discovery.Mode,
	}
	if result.Discovery.Selected != nil {
		selected := result.Discovery.Selected
		lines = append(lines, "Selected server: "+valueOrUnavailable(selected.Hostname))
		if selected.City != "" || selected.Country != "" {
			lines = append(lines, fmt.Sprintf("Selected location: %s, %s", valueOrUnavailable(selected.City), valueOrUnavailable(selected.Country)))
		}
	}
	for index, candidate := range result.Discovery.Candidates {
		lines = append(lines, fmt.Sprintf("Candidate %d: machine=%s hostname=%s city=%s country=%s (signed URLs and access tokens redacted)",
			index+1,
			valueOrUnavailable(candidate.Machine), valueOrUnavailable(candidate.Hostname),
			valueOrUnavailable(candidate.City), valueOrUnavailable(candidate.Country)))
	}
	for _, name := range []string{"download", "upload"} {
		direction, ok := result.Directions[name]
		if !ok {
			continue
		}
		lines = append(lines,
			fmt.Sprintf("%s: %s", title(name), direction.Status),
			"  Throughput: "+floatOrUnavailable(direction.ThroughputMbps)+" Mbit/s (source: "+direction.ThroughputSource+"; plane: "+direction.MeasurementPlane+")",
			"  Elapsed: "+intOrUnavailable(direction.ElapsedUS)+" µs; bytes: "+intOrUnavailable(direction.Bytes),
			"  Min RTT: "+floatOrUnavailable(direction.MinRTTMs)+" ms (latest server TCPInfo)",
			"  Smoothed RTT: "+floatOrUnavailable(direction.SmoothedRTTMs)+" ms",
			"  Byte retransmission: "+floatOrUnavailable(direction.RetransmissionPercent)+"% (not packet loss)",
			"  UUID: "+stringPointerOrUnavailable(direction.UUID),
		)
		if name == "download" {
			lines = append(lines, "  Server diagnostic throughput: "+floatOrUnavailable(direction.ServerDiagnosticMbps)+" Mbit/s (server TCPInfo.BytesAcked)")
		} else {
			lines = append(lines, "  Client application diagnostic: "+floatOrUnavailable(direction.ClientApplicationMbps)+" Mbit/s (not primary upload throughput)")
		}
	}
	lines = append(lines, "Packet loss: unavailable (unsupported; byte retransmission is not packet loss)")
	for _, warning := range result.Warnings {
		lines = append(lines, "Warning: "+warning)
	}
	for _, issue := range result.Errors {
		lines = append(lines, fmt.Sprintf("Error [%s]: %s", issue.Code, issue.Message))
	}
	lines = append(lines,
		"Privacy: raw measurements and your public IP are published indefinitely under CC0; there is no opt-out.",
		"Archive availability: approximately 24 hours (not immediate); no per-test result/share URL is supported.",
	)
	return writer.Human(lines...)
}

func renderCSV(writer *output.Writer, result *Result) error {
	warnings, err := json.Marshal(result.Warnings)
	if err != nil {
		return err
	}
	errorsJSON, err := json.Marshal(result.Errors)
	if err != nil {
		return err
	}
	base := []string{
		result.SchemaVersion, result.Profile, result.Provider, result.Protocol.Name, result.Protocol.SpecVersion, result.Protocol.Transport,
		result.Client.Name, result.Client.Version, result.Client.GoVersion, result.Client.NDT7ClientGoVersion,
		result.Discovery.Mode, "", "", "",
		result.StartedAt.Format(time.RFC3339Nano), result.EndedAt.Format(time.RFC3339Nano),
	}
	suffix := []string{"false", string(warnings), string(errorsJSON), "true", result.Publication.ExpectedArchiveAvailability}
	records := [][]string{}
	if len(result.Directions) == 0 {
		if len(result.Discovery.Candidates) == 0 {
			records = append(records, csvRecord(base, nil, result.Status, suffix))
		}
		for _, candidate := range result.Discovery.Candidates {
			rowBase := append([]string(nil), base...)
			rowBase[11], rowBase[12], rowBase[13] = candidate.Hostname, candidate.City, candidate.Country
			records = append(records, csvRecord(rowBase, nil, "available", suffix))
		}
	} else {
		for _, name := range []string{"download", "upload"} {
			direction, ok := result.Directions[name]
			if !ok {
				continue
			}
			rowBase := append([]string(nil), base...)
			if result.Discovery.Selected != nil {
				rowBase[11] = result.Discovery.Selected.Hostname
				rowBase[12] = result.Discovery.Selected.City
				rowBase[13] = result.Discovery.Selected.Country
			}
			records = append(records, csvRecord(rowBase, direction, name, suffix))
		}
	}
	return writer.Delimited(csvHeader, records)
}

func csvRecord(base []string, direction *Direction, nameOrStatus string, suffix []string) []string {
	name := ""
	status := nameOrStatus
	if direction != nil {
		name = nameOrStatus
		status = direction.Status
	}
	row := append([]string(nil), base...)
	row = append(row, name, status, "", "", "", "", "", "", "", "", "")
	if direction != nil {
		row[18] = stringPointer(direction.UUID)
		row[19] = floatPointer(direction.ThroughputMbps)
		row[20] = direction.ThroughputSource
		row[21] = direction.MeasurementPlane
		row[22] = intPointer(direction.ElapsedUS)
		row[23] = intPointer(direction.Bytes)
		row[24] = floatPointer(direction.MinRTTMs)
		row[25] = floatPointer(direction.SmoothedRTTMs)
		row[26] = floatPointer(direction.RetransmissionPercent)
	}
	return append(row, suffix...)
}

func valueOrUnavailable(value string) string {
	if value == "" {
		return "unavailable"
	}
	return value
}

func stringPointerOrUnavailable(value *string) string {
	if value == nil || *value == "" {
		return "unavailable"
	}
	return *value
}

func floatOrUnavailable(value *float64) string {
	if value == nil {
		return "unavailable"
	}
	return strconv.FormatFloat(*value, 'f', 3, 64)
}

func intOrUnavailable(value *int64) string {
	if value == nil {
		return "unavailable"
	}
	return strconv.FormatInt(*value, 10)
}

func floatPointer(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(*value, 'g', -1, 64)
}

func intPointer(value *int64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatInt(*value, 10)
}

func stringPointer(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func title(value string) string {
	if value == "" {
		return value
	}
	return string(value[0]-'a'+'A') + value[1:]
}
