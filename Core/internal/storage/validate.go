package storage

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxGroupNameRunes  = 64
	maxTagNameRunes    = 48
	maxTagCount        = 32
	maxHostNameRunes   = 128
	maxHostnameRunes   = 255
	maxUsernameRunes   = 128
	maxDomainRunes     = 255
	maxRemoteHostRunes = 255
	maxNotesRunes      = 4096
)

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

func normalizeGroupName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalidf("group name is required")
	}
	if err := validateSingleLine("group name", name, maxGroupNameRunes); err != nil {
		return "", err
	}
	return name, nil
}

func normalizeTagName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", invalidf("tag name is required")
	}
	if err := validateSingleLine("tag name", name, maxTagNameRunes); err != nil {
		return "", err
	}
	return name, nil
}

func validateSingleLine(field, value string, maxRunes int) error {
	if value == "" {
		return invalidf("%s is required", field)
	}
	if utf8.RuneCountInString(value) > maxRunes {
		return invalidf("%s exceeds %d characters", field, maxRunes)
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return invalidf("%s contains control characters", field)
		}
	}
	return nil
}

func validateNoWhitespace(field, value string, maxRunes int) error {
	if utf8.RuneCountInString(value) > maxRunes {
		return invalidf("%s exceeds %d characters", field, maxRunes)
	}
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return invalidf("%s must not contain whitespace or control characters", field)
		}
	}
	return nil
}

func normalizeHostInput(in HostInput) (HostInput, error) {
	var out HostInput

	out.Name = strings.TrimSpace(in.Name)
	if err := validateSingleLine("host name", out.Name, maxHostNameRunes); err != nil {
		return HostInput{}, err
	}

	out.Hostname = strings.TrimSpace(in.Hostname)
	if out.Hostname == "" {
		return HostInput{}, invalidf("hostname is required")
	}
	if err := validateNoWhitespace("hostname", out.Hostname, maxHostnameRunes); err != nil {
		return HostInput{}, err
	}

	out.Port = in.Port
	if out.Port == 0 {
		out.Port = DefaultSSHPort
	}
	if out.Port < 1 || out.Port > 65535 {
		return HostInput{}, invalidf("port must be between 1 and 65535")
	}

	out.Username = strings.TrimSpace(in.Username)
	if err := validateNoWhitespace("username", out.Username, maxUsernameRunes); err != nil {
		return HostInput{}, err
	}

	out.RDPPort = in.RDPPort
	if out.RDPPort == 0 {
		out.RDPPort = DefaultRDPPort
	}
	if out.RDPPort < 1 || out.RDPPort > 65535 {
		return HostInput{}, invalidf("rdpPort must be between 1 and 65535")
	}

	out.RDPUsername = strings.TrimSpace(in.RDPUsername)
	if err := validateNoWhitespace("rdpUsername", out.RDPUsername, maxUsernameRunes); err != nil {
		return HostInput{}, err
	}

	out.RDPDomain = strings.TrimSpace(in.RDPDomain)
	if err := validateNoWhitespace("rdpDomain", out.RDPDomain, maxDomainRunes); err != nil {
		return HostInput{}, err
	}

	out.VNCRemoteHost = strings.TrimSpace(in.VNCRemoteHost)
	if out.VNCRemoteHost == "" {
		out.VNCRemoteHost = DefaultVNCRemoteHost
	}
	if strings.HasPrefix(out.VNCRemoteHost, "-") {
		return HostInput{}, invalidf("vncRemoteHost must not start with '-'")
	}
	if err := validateNoWhitespace("vncRemoteHost", out.VNCRemoteHost, maxRemoteHostRunes); err != nil {
		return HostInput{}, err
	}

	out.VNCRemotePort = in.VNCRemotePort
	if out.VNCRemotePort == 0 {
		out.VNCRemotePort = DefaultVNCRemotePort
	}
	if out.VNCRemotePort < 1 || out.VNCRemotePort > 65535 {
		return HostInput{}, invalidf("vncRemotePort must be between 1 and 65535")
	}

	out.Favorite = in.Favorite

	if in.GroupID != nil {
		if *in.GroupID <= 0 {
			return HostInput{}, invalidf("groupId must be a positive integer")
		}
		id := *in.GroupID
		out.GroupID = &id
	}

	out.Notes = strings.TrimSpace(in.Notes)
	if utf8.RuneCountInString(out.Notes) > maxNotesRunes {
		return HostInput{}, invalidf("notes exceeds %d characters", maxNotesRunes)
	}
	for _, r := range out.Notes {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) {
			return HostInput{}, invalidf("notes contains unsupported control characters")
		}
	}

	out.Tags = make([]string, 0, len(in.Tags))
	seen := make(map[string]struct{}, len(in.Tags))
	for _, raw := range in.Tags {
		name, err := normalizeTagName(raw)
		if err != nil {
			return HostInput{}, err
		}
		key := strings.ToLower(name)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out.Tags = append(out.Tags, name)
		if len(out.Tags) > maxTagCount {
			return HostInput{}, invalidf("host has more than %d tags", maxTagCount)
		}
	}
	return out, nil
}

func validatePositiveID(field string, id int64) error {
	if id <= 0 {
		return invalidf("%s must be a positive integer", field)
	}
	return nil
}
