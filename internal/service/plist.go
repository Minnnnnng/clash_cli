package service

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strings"
)

// PlistConfig defines the parameters rendered into a launchd agent plist.
type PlistConfig struct {
	Label      string
	BinaryPath string
	LogPath    string
	RunAtLoad  *bool
}

// RenderPlist validates PlistConfig and renders a macOS launchd XML property list.
func RenderPlist(pc PlistConfig) ([]byte, error) {
	if strings.TrimSpace(pc.Label) == "" {
		return nil, fmt.Errorf("plist label must not be empty")
	}
	if err := validatePlistPath("binary path", pc.BinaryPath); err != nil {
		return nil, err
	}
	if err := validatePlistPath("log path", pc.LogPath); err != nil {
		return nil, err
	}

	label, err := escapeXML(pc.Label)
	if err != nil {
		return nil, fmt.Errorf("escape label: %w", err)
	}
	binaryPath, err := escapeXML(pc.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("escape binary path: %w", err)
	}
	logPath, err := escapeXML(pc.LogPath)
	if err != nil {
		return nil, fmt.Errorf("escape log path: %w", err)
	}

	runAtLoadTag := "\t<true/>\n"
	if pc.RunAtLoad != nil && !*pc.RunAtLoad {
		runAtLoadTag = "\t<false/>\n"
	}

	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	buf.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	buf.WriteString(`<plist version="1.0">` + "\n")
	buf.WriteString(`<dict>` + "\n")
	buf.WriteString("\t<key>Label</key>\n")
	buf.WriteString("\t<string>" + label + "</string>\n")
	buf.WriteString("\t<key>ProgramArguments</key>\n")
	buf.WriteString("\t<array>\n")
	buf.WriteString("\t\t<string>" + binaryPath + "</string>\n")
	buf.WriteString("\t\t<string>boot</string>\n")
	buf.WriteString("\t</array>\n")
	buf.WriteString("\t<key>RunAtLoad</key>\n")
	buf.WriteString(runAtLoadTag)
	buf.WriteString("\t<key>KeepAlive</key>\n")
	buf.WriteString("\t<dict>\n")
	buf.WriteString("\t\t<key>SuccessfulExit</key>\n")
	buf.WriteString("\t\t<false/>\n")
	buf.WriteString("\t</dict>\n")
	buf.WriteString("\t<key>ThrottleInterval</key>\n")
	buf.WriteString("\t<integer>10</integer>\n")
	buf.WriteString("\t<key>StandardOutPath</key>\n")
	buf.WriteString("\t<string>" + logPath + "</string>\n")
	buf.WriteString("\t<key>StandardErrorPath</key>\n")
	buf.WriteString("\t<string>" + logPath + "</string>\n")
	buf.WriteString(`</dict>` + "\n")
	buf.WriteString(`</plist>` + "\n")

	return buf.Bytes(), nil
}

func validatePlistPath(field, p string) error {
	if strings.TrimSpace(p) == "" {
		return fmt.Errorf("%s must not be empty", field)
	}
	if strings.Contains(p, "~") {
		return fmt.Errorf("%s %q must not contain ~", field, p)
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("%s %q must be an absolute path", field, p)
	}
	return nil
}

func escapeXML(s string) (string, error) {
	var b bytes.Buffer
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		return "", err
	}
	return b.String(), nil
}
