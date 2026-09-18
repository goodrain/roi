package diskio

import (
	"encoding/json"
	"fmt"
	"math"
)

const (
	EtcdWALPath            = "/var/lib/rancher/rke2/server/db/etcd/member/wal"
	MaxP99Millis           = 20.0
	MaxWarningP99Millis    = 50.0
	initialSeconds         = 5
	retestSeconds          = 15
	minimumSamples         = 100
	runtimeToleranceMillis = 50
)

// Measurement describes completed synchronous writes, not buffered write latency.
type Measurement struct {
	P99Millis     float64
	Samples       uint64
	RuntimeMillis int64
}

type Result struct {
	Measurement
	Path          string
	TestDirectory string
	Pass          bool
	Warning       bool // valid measurement that requires explicit user acceptance
	Retested      bool
}

func parseFio(output string) (Measurement, error) {
	var report struct {
		Jobs []struct {
			Error *int `json:"error"`
			Write struct {
				Bytes   uint64 `json:"io_bytes"`
				Runtime int64  `json:"runtime"`
			} `json:"write"`
			Sync struct {
				Latency struct {
					Samples     uint64             `json:"N"`
					Percentiles map[string]float64 `json:"percentile"`
				} `json:"lat_ns"`
			} `json:"sync"`
		} `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		return Measurement{}, fmt.Errorf("invalid fio JSON: %w", err)
	}
	if len(report.Jobs) != 1 {
		return Measurement{}, fmt.Errorf("expected exactly one fio job")
	}
	job := report.Jobs[0]
	if job.Error == nil || *job.Error != 0 {
		return Measurement{}, fmt.Errorf("fio job failed or omitted its error status")
	}
	// fio 3.42 sync.total_ios excludes fdatasync; lat_ns.N counts its samples.
	p99, ok := job.Sync.Latency.Percentiles["99.000000"]
	if !ok || p99 <= 0 || math.IsNaN(p99) || math.IsInf(p99, 0) || job.Sync.Latency.Samples == 0 || job.Write.Bytes == 0 || job.Write.Runtime <= 0 {
		return Measurement{}, fmt.Errorf("fio returned incomplete synchronous-write statistics")
	}
	return Measurement{P99Millis: p99 / 1e6, Samples: job.Sync.Latency.Samples, RuntimeMillis: job.Write.Runtime}, nil
}

func evaluateProbe(measure func(seconds int) (Measurement, error)) (Result, error) {
	m, err := measure(initialSeconds)
	result := Result{Measurement: m}
	if err != nil {
		return result, err
	}
	if err := validateRuntime(m, initialSeconds); err != nil {
		return result, err
	}
	// Confirm slight runtime shortfalls with one longer probe. fio's write
	// statistics can finish a few milliseconds short of the configured runtime.
	if m.RuntimeMillis < initialSeconds*1000 || (m.P99Millis >= MaxP99Millis*0.8 && m.P99Millis <= MaxP99Millis*1.2) || m.Samples < minimumSamples {
		result.Retested = true
		m, err = measure(retestSeconds)
		result.Measurement = m
		if err != nil {
			return result, fmt.Errorf("disk IO retest failed: %w", err)
		}
		if err := validateRuntime(m, retestSeconds); err != nil {
			return result, fmt.Errorf("disk IO retest failed: %w", err)
		}
	}
	if m.Samples < minimumSamples {
		return result, fmt.Errorf("insufficient sync latency samples: %d (minimum %d)", m.Samples, minimumSamples)
	}
	result.Pass = m.P99Millis <= MaxP99Millis
	result.Warning = m.P99Millis > MaxP99Millis && m.P99Millis <= MaxWarningP99Millis
	return result, nil
}

func validateRuntime(m Measurement, seconds int) error {
	expected := int64(seconds) * 1000
	if m.RuntimeMillis < expected-runtimeToleranceMillis {
		return fmt.Errorf("fio stopped early: %d ms (expected %d ms, tolerance %d ms)", m.RuntimeMillis, expected, runtimeToleranceMillis)
	}
	return nil
}
