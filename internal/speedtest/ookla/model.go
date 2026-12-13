package ookla

import (
	"net"
	"strconv"
	"strings"
)

// Server describes an advertised or explicitly injected native endpoint.
type Server struct {
	ID       int64  `json:"id"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Name     string `json:"name"`
	Location string `json:"location"`
	Country  string `json:"country"`
	IP       string `json:"ip,omitempty"`
}

func (s Server) Address() string {
	host := strings.TrimPrefix(strings.TrimSuffix(s.Host, "]"), "[")
	port := s.Port
	if port == 0 {
		port = 8080
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

type InterfaceInfo struct {
	InternalIP string `json:"internalIp,omitempty"`
	Name       string `json:"name,omitempty"`
	MACAddress string `json:"macAddr,omitempty"`
	IsVPN      bool   `json:"isVpn"`
	ExternalIP string `json:"externalIp,omitempty"`
}

type pingResult struct {
	Jitter  float64 `json:"jitter"`
	Latency float64 `json:"latency"`
	Low     float64 `json:"low"`
	High    float64 `json:"high"`
}

type transferResult struct {
	Bandwidth   int64         `json:"bandwidth"`
	Bytes       int64         `json:"bytes"`
	Elapsed     int64         `json:"elapsed"`
	Connections int           `json:"connections,omitempty"`
	Method      string        `json:"uploadMethod,omitempty"`
	Latency     *LatencyStats `json:"latency,omitempty"`
}

type selectionCandidate struct {
	Latency   float64   `json:"latency,omitempty"`
	Error     string    `json:"error,omitempty"`
	ErrorCode int       `json:"errorCode,omitempty"`
	Server    Server    `json:"server"`
	Samples   []float64 `json:"-"`
}

type selectionDetails struct {
	SelectedServerID int64                `json:"selectedServerId"`
	SelectedLatency  float64              `json:"selectedLatency,omitempty"`
	SelectionMethod  string               `json:"selectionMethod,omitempty"`
	Servers          []selectionCandidate `json:"servers"`
}

type Result struct {
	Profile         string            `json:"profile"`
	Type            string            `json:"type"`
	Timestamp       string            `json:"timestamp"`
	Ping            pingResult        `json:"ping"`
	Download        transferResult    `json:"download"`
	Upload          transferResult    `json:"upload"`
	PacketLoss      *float64          `json:"packetLoss,omitempty"`
	Selection       *selectionDetails `json:"serverSelection,omitempty"`
	ISP             string            `json:"isp"`
	Interface       *InterfaceInfo    `json:"interface,omitempty"`
	Server          Server            `json:"server"`
	Result          persistenceState  `json:"result"`
	LoadedUDPStatus string            `json:"loadedUdpStatus,omitempty"`
	Diagnostics     []string          `json:"diagnostics,omitempty"`
}

type testStartModel struct {
	ISP       string         `json:"isp"`
	Interface *InterfaceInfo `json:"interface,omitempty"`
	Server    Server         `json:"server"`
}

type pingProgress struct {
	Jitter   float64 `json:"jitter"`
	Latency  float64 `json:"latency"`
	Progress float64 `json:"progress"`
}

type transferProgressModel struct {
	Bandwidth int64           `json:"bandwidth"`
	Bytes     int64           `json:"bytes"`
	Elapsed   int64           `json:"elapsed"`
	Latency   *loadedProgress `json:"latency,omitempty"`
	Progress  float64         `json:"progress"`
}

type loadedProgress struct {
	IQM float64 `json:"iqm"`
}
