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
	"fmt"
	"os"

	"github.com/sirupsen/logrus"
)

// Log is the global logger instance
var Log *ROILogger

// ROILogger wraps logrus with custom configuration
type ROILogger struct {
	*logrus.Logger
	debug bool
}

// Config holds logger configuration
type Config struct {
	Debug   bool // Enable debug level logging in console
	NoColor bool // Disable colors in console output
}

// NewLogger creates a new ROI logger instance
func NewLogger(cfg Config) *ROILogger {
	logger := logrus.New()

	// Console formatter with colors
	consoleFormatter := &ConsoleFormatter{
		TimestampFormat: "2006-01-02 15:04:05", // 格式: 2025-01-01 00:00:00
		NoColors:        cfg.NoColor,
		ShowLevel:       logrus.WarnLevel, // Only show level for Warn and above in console
	}

	// Set console output
	logger.SetOutput(os.Stdout)
	logger.SetFormatter(consoleFormatter)

	// Set log level based on debug flag
	if cfg.Debug {
		logger.SetLevel(logrus.DebugLevel)
	} else {
		logger.SetLevel(logrus.InfoLevel)
	}

	return &ROILogger{
		Logger: logger,
		debug:  cfg.Debug,
	}
}

// Init initializes the global logger
func Init(cfg Config) {
	Log = NewLogger(cfg)
}

// InitForTest initializes a minimal logger for testing
func InitForTest() {
	Init(Config{
		Debug:   false,
		NoColor: true,
	})
}

// Helper methods for common logging patterns

// Phase logs a phase header (e.g., "[1/9] Installing RKE2")
func (l *ROILogger) Phase(current, total int, name string) {
	l.WithFields(logrus.Fields{
		"phase": fmt.Sprintf("%d/%d", current, total),
	}).Infof("Phase: %s", name)
}

// Success logs a success message with ✓ symbol
func (l *ROILogger) Success(msg string, args ...interface{}) {
	l.Infof("✓ "+msg, args...)
}

// Failure logs a failure message with ✗ symbol
func (l *ROILogger) Failure(msg string, args ...interface{}) {
	l.Errorf("✗ "+msg, args...)
}

// Step logs a step within a phase
func (l *ROILogger) Step(msg string, args ...interface{}) {
	l.Infof("  - "+msg, args...)
}

// SubStep logs a sub-step with deeper indentation
func (l *ROILogger) SubStep(msg string, args ...interface{}) {
	l.Infof("    • "+msg, args...)
}

// Message logs a message from a specific host
func (l *ROILogger) Message(host, msg string) {
	l.WithField("host", host).Debug(msg)
}

// Messagef logs a formatted message from a specific host
func (l *ROILogger) Messagef(host, format string, args ...interface{}) {
	l.WithField("host", host).Debugf(format, args...)
}

// Host returns a logger with host field pre-set
func (l *ROILogger) Host(hostname string) *logrus.Entry {
	return l.WithField("host", hostname)
}

// Component returns a logger with component field pre-set
func (l *ROILogger) Component(component string) *logrus.Entry {
	return l.WithField("component", component)
}

// IsDebug returns whether debug mode is enabled
func (l *ROILogger) IsDebug() bool {
	return l.debug
}

// Progress prints a progress message that updates in-place (same line)
// Use this for download progress bars and similar real-time updates
func (l *ROILogger) Progress(format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	// Use \r to return to start of line, and clear to end with spaces if needed
	fmt.Fprintf(os.Stdout, "\r%s", msg)
}

// ProgressDone completes a progress line and moves to next line
func (l *ROILogger) ProgressDone() {
	fmt.Fprintln(os.Stdout)
}
