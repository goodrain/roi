package service

import (
	"fmt"
	"sort"

	"github.com/rainbond/rainbond-offline-installer/internal/check/production"
)

type checkLogLine struct {
	level string
	text  string
}

func renderProductionReportLines(report *production.ProductionCheckReport) []checkLogLine {
	if report == nil {
		return nil
	}

	var lines []checkLogLine
	lines = append(lines, checkLogLine{level: "message", text: "message: [production] Hardware checks"})

	hardwareKeys := make([]string, 0, len(report.HardwareResults))
	for key := range report.HardwareResults {
		hardwareKeys = append(hardwareKeys, key)
	}
	sort.Strings(hardwareKeys)
	for _, key := range hardwareKeys {
		result := report.HardwareResults[key]
		lines = append(lines, checkLogLine{
			level: "message",
			text:  fmt.Sprintf("message: [%s] hardware: %d cores, %dGB RAM, %dGB disk", key, result.CPUCores, result.MemoryGB, result.DiskSpaceGB),
		})
		for _, warning := range result.Warnings {
			lines = append(lines, checkLogLine{level: "warning", text: fmt.Sprintf("warning: [%s] %s", key, warning)})
		}
		for _, errMsg := range result.Errors {
			lines = append(lines, checkLogLine{level: "error", text: fmt.Sprintf("error: [%s] %s", key, errMsg)})
		}
	}

	if len(report.DiskIOResults) > 0 {
		lines = append(lines, checkLogLine{level: "message", text: "message: [production] Disk I/O checks"})
		diskKeys := make([]string, 0, len(report.DiskIOResults))
		for key := range report.DiskIOResults {
			diskKeys = append(diskKeys, key)
		}
		sort.Strings(diskKeys)
		for _, key := range diskKeys {
			result := report.DiskIOResults[key]
			lines = append(lines, checkLogLine{
				level: "message",
				text:  fmt.Sprintf("message: [%s] read %.0f MB/s, write %.0f MB/s, %d/%d IOPS", key, result.ReadMBps, result.WriteMBps, result.ReadIOPS, result.WriteIOPS),
			})
			if result.Message != "" {
				level := "message"
				if !result.Pass {
					level = "error"
				}
				lines = append(lines, checkLogLine{level: level, text: fmt.Sprintf("%s: [%s] %s", level, key, result.Message)})
			}
		}
	}

	if len(report.NetworkResults) > 0 {
		lines = append(lines, checkLogLine{level: "message", text: "message: [production] Network checks"})
		for _, result := range report.NetworkResults {
			target := fmt.Sprintf("%s→%s", result.SourceNode, result.TargetNode)
			lines = append(lines, checkLogLine{
				level: "message",
				text:  fmt.Sprintf("message: [%s] %.2fms latency, %.0f Mbps, %.2f%% loss", target, result.Latency, result.Bandwidth, result.PacketLoss),
			})
			if result.Message != "" {
				level := "message"
				if !result.Pass {
					level = "error"
				}
				lines = append(lines, checkLogLine{level: level, text: fmt.Sprintf("%s: [%s] %s", level, target, result.Message)})
			}
		}
	}

	lines = append(lines, checkLogLine{
		level: "message",
		text:  fmt.Sprintf("message: [production] Duration: %s", report.Duration),
	})

	return lines
}

func flattenCheckLogLines(lines []checkLogLine) []string {
	flat := make([]string, 0, len(lines))
	for _, line := range lines {
		flat = append(flat, line.text)
	}
	return flat
}
