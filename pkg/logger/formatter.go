/*
Copyright 2025 Rainbond Offline Installer Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package logger

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/sirupsen/logrus"
)

// ConsoleFormatter formats logs for console output with colors
type ConsoleFormatter struct {
	TimestampFormat string
	NoColors        bool
	ShowLevel       logrus.Level // Only show level when entry.Level >= ShowLevel
}

// FileFormatter formats logs for file output without colors
type FileFormatter struct {
	TimestampFormat string
}

// Format implements logrus.Formatter for ConsoleFormatter
func (f *ConsoleFormatter) Format(entry *logrus.Entry) ([]byte, error) {
	b := &bytes.Buffer{}

	// Write timestamp in format: 2006-01-02 15:04:05
	timestampFormat := f.TimestampFormat
	if timestampFormat == "" {
		timestampFormat = "2006-01-02 15:04:05"
	}
	b.WriteString(entry.Time.Format(timestampFormat))
	b.WriteString(" ")

	// Write level in format: INFO:, WARN:, ERROR:
	levelText := strings.ToUpper(entry.Level.String())
	if !f.NoColors {
		levelColor := getColorByLevel(entry.Level)
		fmt.Fprintf(b, "\x1b[%dm%s:\x1b[0m ", levelColor, levelText)
	} else {
		fmt.Fprintf(b, "%s: ", levelText)
	}

	// Write fields if present
	if len(entry.Data) > 0 {
		f.writeFields(b, entry)
		b.WriteString(" ")
	}

	// Write message
	b.WriteString(entry.Message)
	b.WriteByte('\n')

	return b.Bytes(), nil
}

// Format implements logrus.Formatter for FileFormatter
func (f *FileFormatter) Format(entry *logrus.Entry) ([]byte, error) {
	b := &bytes.Buffer{}

	// Write timestamp
	timestampFormat := f.TimestampFormat
	if timestampFormat == "" {
		timestampFormat = "2006-01-02 15:04:05"
	}
	b.WriteString(entry.Time.Format(timestampFormat))

	// Write level (always show in file)
	fmt.Fprintf(b, " [%s]", strings.ToUpper(entry.Level.String()))

	// Write fields if present
	if len(entry.Data) > 0 {
		f.writeFields(b, entry)
	}

	// Write message
	b.WriteString(" ")
	b.WriteString(entry.Message)
	b.WriteByte('\n')

	return b.Bytes(), nil
}

// writeFields writes structured fields to the buffer
func (f *ConsoleFormatter) writeFields(b *bytes.Buffer, entry *logrus.Entry) {
	if len(entry.Data) == 0 {
		return
	}

	// Get sorted field keys
	keys := make([]string, 0, len(entry.Data))
	for k := range entry.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Write fields in format [key:value]
	b.WriteString("[")
	for i, key := range keys {
		if i > 0 {
			b.WriteString(" | ")
		}
		fmt.Fprintf(b, "%s:%v", key, entry.Data[key])
	}
	b.WriteString("]")
}

// writeFields writes structured fields to the buffer for file output
func (f *FileFormatter) writeFields(b *bytes.Buffer, entry *logrus.Entry) {
	if len(entry.Data) == 0 {
		return
	}

	// Get sorted field keys
	keys := make([]string, 0, len(entry.Data))
	for k := range entry.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	// Write fields in format [key:value]
	b.WriteString(" [")
	for i, key := range keys {
		if i > 0 {
			b.WriteString(" | ")
		}
		fmt.Fprintf(b, "%s:%v", key, entry.Data[key])
	}
	b.WriteString("]")
}

// Color constants
const (
	colorRed    = 31
	colorYellow = 33
	colorBlue   = 36
	colorGray   = 37
)

// getColorByLevel returns the ANSI color code for a log level
func getColorByLevel(level logrus.Level) int {
	switch level {
	case logrus.DebugLevel, logrus.TraceLevel:
		return colorGray
	case logrus.InfoLevel:
		return colorBlue
	case logrus.WarnLevel:
		return colorYellow
	case logrus.ErrorLevel, logrus.FatalLevel, logrus.PanicLevel:
		return colorRed
	default:
		return colorBlue
	}
}
