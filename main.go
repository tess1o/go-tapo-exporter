package main

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	tapoEmail            = "TAPO_EMAIL"
	tapoPassword         = "TAPO_PASSWORD"
	tapoConfigLocation   = "TAPO_CONFIG_LOCATION"
	tapoListenAddr       = "TAPO_LISTEN_ADDR"
	defaultPort          = "8086"
	metricPrefix         = "tapo"
	fetchIntervalSeconds = 30
)

func main() {
	slog.SetLogLoggerLevel(slog.LevelInfo)
	username := os.Getenv(tapoEmail)
	password := os.Getenv(tapoPassword)
	configLocation := os.Getenv(tapoConfigLocation)
	listenAddr, err := normalizeListenAddr(strings.TrimSpace(os.Getenv(tapoListenAddr)))
	if err != nil {
		slog.Error("invalid TAPO_LISTEN_ADDR", "error", err)
		os.Exit(1)
	}

	if username == "" || password == "" || configLocation == "" {
		slog.Error("TAPO_USERNAME, TAPO_PASSWORD and TAPO_CONFIG_LOCATION must be set")
		os.Exit(1)
	}

	devices, err := getDevices(configLocation)
	if err != nil {
		slog.Error("Error getting devices", "error", err)
		os.Exit(1)
	}

	config := PrometheusConfig{
		ListenAddr: listenAddr,
		Prefix:     metricPrefix,
		Devices:    devices,
	}
	exporter, err := NewPrometheusExporter(&config)
	if err != nil {
		slog.Error("Failed to start HTTP server", "error", err)
		os.Exit(1)
	}

	initSmartPlugs(devices.SmartPlugs, username, password, exporter)
	initTSeries(devices.TSeries, username, password, exporter)
	initPowerStrips(devices.PowerStrips, username, password, exporter)

	ticker := time.NewTicker(fetchIntervalSeconds * time.Second)
	for _ = time.Now(); ; _ = <-ticker.C {
		for _, device := range devices.SmartPlugs {
			go handleSmartPlug(device)
		}
		for _, device := range devices.TSeries {
			go handleTSeries(device)
		}
		for _, device := range devices.PowerStrips {
			go handlePowerStrip(device)
		}
	}
}

func getDevices(configLocation string) (*Devices, error) {
	configFile, err := os.Open(configLocation)
	if err != nil {
		return nil, err
	}

	defer configFile.Close()

	configData, err := io.ReadAll(configFile)
	if err != nil {
		return nil, err
	}

	devices, err := ReadDevices(configData)
	if err != nil {
		return nil, err
	}
	slog.Info("Devices from config", "devices", devices)
	return devices, nil
}

// validPort validates a port in string form (1-65535).
func validPort(s string) error {
	p, err := strconv.ParseUint(s, 10, 16)
	if err != nil || p < 1 {
		return fmt.Errorf("invalid port %q", s)
	}
	return nil
}

// normalizeListenAddr expands a TAPO_LISTEN_ADDR value into a full host:port
// listen address, applying the default port when the value is a bare port,
// host or IP address.
func normalizeListenAddr(v string) (string, error) {
	// bare port ("9000")
	if _, err := strconv.ParseUint(v, 10, 64); err == nil {
		if err := validPort(v); err != nil {
			return "", err
		}
		return ":" + v, nil
	}
	_, port, splitErr := net.SplitHostPort(v)
	if splitErr == nil {
		if err := validPort(port); err != nil {
			return "", err
		}
		return v, nil
	}
	// no port in the value: a bare host or IP address gets the default port
	host := v
	if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(v, "["), "]")
	}
	if net.ParseIP(host) != nil || !strings.Contains(v, ":") {
		return net.JoinHostPort(host, defaultPort), nil
	}
	return "", fmt.Errorf("invalid listen address %q: %w", v, splitErr)
}
