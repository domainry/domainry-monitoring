package main

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
)

const maxWebhookURLBytes = 4096

func main() {
	primaryPath := flag.String("primary", "", "path to the primary on-call webhook URL secret")
	fallbackPath := flag.String("fallback", "", "path to the fallback on-call webhook URL secret")
	flag.Parse()
	if err := validate(*primaryPath, *fallbackPath); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "on-call configuration is invalid:", err)
		os.Exit(1)
	}
	_, _ = fmt.Fprintln(os.Stdout, "validated distinct primary and fallback on-call webhook URL secrets")
}

func validate(primaryPath, fallbackPath string) error {
	primary, err := readWebhookURL("primary", primaryPath)
	if err != nil {
		return err
	}
	fallback, err := readWebhookURL("fallback", fallbackPath)
	if err != nil {
		return err
	}
	if primary.String() == fallback.String() || strings.EqualFold(primary.Hostname(), fallback.Hostname()) {
		return errors.New("primary and fallback webhook URLs must use different hosts and failure domains")
	}
	return nil
}

func readWebhookURL(name, path string) (*url.URL, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, fmt.Errorf("%s webhook URL secret path is required", name)
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat %s webhook URL secret: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s webhook URL secret must be a regular file", name)
	}
	if info.Size() <= 0 || info.Size() > maxWebhookURLBytes {
		return nil, fmt.Errorf("%s webhook URL secret must contain 1..%d bytes", name, maxWebhookURLBytes)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s webhook URL secret: %w", name, err)
	}
	value := strings.TrimSpace(string(raw))
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return nil, fmt.Errorf("%s webhook URL must be an absolute HTTPS URL without userinfo or fragment", name)
	}
	return parsed, nil
}
