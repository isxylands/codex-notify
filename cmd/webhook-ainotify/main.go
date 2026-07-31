package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	configPath                      = "~/webhook-ainotify.env"
	defaultCodexConfigPath          = "~/.codex/config.toml"
	defaultSummaryMaxChars          = 800
	defaultFilterInternalTitleTurns = true
	minSummaryMaxChars              = 200
	maxSummaryMaxChars              = 2048
	filterInternalTitleTurnsKey     = "FILTER_INTERNAL_TITLE_TURNS"
)

var webhookKeys = []string{
	"DINGTALK_WEBHOOK",
	"DINGTALK_WEBHOOK_URL",
	"WEBHOOK_URL",
}

var now = time.Now

type CodexNotification struct {
	Type                 string   `json:"type"`
	ThreadID             string   `json:"thread-id"`
	TurnID               string   `json:"turn-id"`
	CWD                  string   `json:"cwd"`
	InputMessages        []string `json:"input-messages"`
	LastAssistantMessage string   `json:"last-assistant-message"`
}

type DingTalkResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
}

type DingTalkConfig struct {
	Webhook                         string
	Secret                          string
	Source                          string
	SummaryMaxChars                 int
	FilterInternalTitleTurns        bool
	FilterInternalTitleTurnsInvalid bool
}

type internalTitleKind uint8

const (
	internalTitleNone internalTitleKind = iota
	internalTitleGeneration
	internalTitleDescriptionUpdate
)

type CodexConfigOptions struct {
	ConfigPath string
	NotifyBin  string
}

func classifyInternalTitleTurn(messages []string) internalTitleKind {
	var matchesGeneration, matchesDescriptionUpdate bool
	for _, message := range messages {
		message = strings.TrimSpace(message)
		normalizedForDescriptionUpdate := strings.ToLower(message)
		if strings.Contains(message, "provide a short title for a task") &&
			strings.Contains(message, "shown in the UI to represent the prompt") &&
			strings.Contains(message, "structured title field") &&
			strings.Contains(message, "structured description field") {
			matchesGeneration = true
		}
		if strings.Contains(normalizedForDescriptionUpdate, "current title") &&
			strings.Contains(normalizedForDescriptionUpdate, "do not respond") &&
			strings.Contains(normalizedForDescriptionUpdate, "structured description field") {
			matchesDescriptionUpdate = true
		}
	}

	switch {
	case matchesGeneration && !matchesDescriptionUpdate:
		return internalTitleGeneration
	case matchesDescriptionUpdate && !matchesGeneration:
		return internalTitleDescriptionUpdate
	default:
		return internalTitleNone
	}
}

func isStructuredTitleResponse(message string) bool {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(message)), &payload); err != nil || len(payload) != 2 {
		return false
	}

	var title, description string
	titleJSON, hasTitle := payload["title"]
	descriptionJSON, hasDescription := payload["description"]
	if !hasTitle || !hasDescription ||
		json.Unmarshal(titleJSON, &title) != nil ||
		json.Unmarshal(descriptionJSON, &description) != nil {
		return false
	}
	return strings.TrimSpace(title) != "" && strings.TrimSpace(description) != ""
}

func isStructuredTitleDescriptionUpdate(message string) bool {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(message)), &payload); err != nil || len(payload) != 1 {
		return false
	}

	descriptionJSON, ok := payload["description"]
	if !ok {
		return false
	}
	var description string
	return json.Unmarshal(descriptionJSON, &description) == nil && strings.TrimSpace(description) != ""
}

func shouldSkipNotification(notification CodexNotification, filterEnabled bool) (internalTitleKind, bool) {
	if !filterEnabled {
		return internalTitleNone, false
	}

	kind := classifyInternalTitleTurn(notification.InputMessages)
	switch kind {
	case internalTitleGeneration:
		if isStructuredTitleResponse(notification.LastAssistantMessage) {
			return kind, true
		}
	case internalTitleDescriptionUpdate:
		if isStructuredTitleDescriptionUpdate(notification.LastAssistantMessage) {
			return kind, true
		}
	}
	return internalTitleNone, false
}

func main() {
	os.Exit(run(os.Args, os.Stderr))
}

func run(args []string, stderr io.Writer) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "ainotify: missing Codex notification JSON argument")
		return 0
	}

	if args[1] == "--config" {
		return runCodexConfig(args[2:], stderr)
	}
	if args[1] == "--set-filter-enabled=false" {
		return runSetFilterEnabled(args[2:], false, stderr)
	}
	if args[1] == "--set-filter-enabled=true" {
		return runSetFilterEnabled(args[2:], true, stderr)
	}

	var notification CodexNotification
	if err := json.Unmarshal([]byte(args[1]), &notification); err != nil {
		fmt.Fprintf(stderr, "ainotify: invalid Codex notification JSON: %v\n", err)
		return 0
	}

	if notification.Type != "agent-turn-complete" {
		return 0
	}

	config, err := resolveDingTalkConfig()
	if err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to resolve webhook: %v\n", err)
		return 0
	}
	if config.FilterInternalTitleTurnsInvalid {
		fmt.Fprintln(stderr, "ainotify: invalid FILTER_INTERNAL_TITLE_TURNS; filtering disabled")
	}
	if kind, skip := shouldSkipNotification(notification, config.FilterInternalTitleTurns); skip {
		switch kind {
		case internalTitleGeneration:
			fmt.Fprintln(stderr, "ainotify: skipped notification reason=internal-title-generation")
		case internalTitleDescriptionUpdate:
			fmt.Fprintln(stderr, "ainotify: skipped notification reason=internal-title-description-update")
		}
		return 0
	}
	if config.Webhook == "" {
		fmt.Fprintf(stderr, "ainotify: no DingTalk webhook configured; checked %s and environment variables\n", configPath)
		return 0
	}

	if err := sendDingTalkText(config, buildMessage(notification, config.SummaryMaxChars)); err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to send DingTalk notification via %s: %v\n", config.Source, err)
		return 0
	}

	return 0
}

func runSetFilterEnabled(args []string, enabled bool, stderr io.Writer) int {
	path := configPath
	for i := 0; i < len(args); i++ {
		if args[i] != "--env-file" {
			fmt.Fprintln(stderr, "ainotify: invalid filter update option")
			return 1
		}
		i++
		if i >= len(args) || strings.TrimSpace(args[i]) == "" {
			fmt.Fprintln(stderr, "ainotify: --env-file requires a path")
			return 1
		}
		path = args[i]
	}

	expanded, err := expandHome(path)
	if err != nil {
		fmt.Fprintln(stderr, "ainotify: failed to resolve filter config path")
		return 1
	}
	if _, err := setFilterEnabled(expanded, enabled); err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to set FILTER_INTERNAL_TITLE_TURNS=%t\n", enabled)
		return 1
	}
	fmt.Fprintf(stderr, "ainotify: FILTER_INTERNAL_TITLE_TURNS=%t\n", enabled)
	return 0
}

func runCodexConfig(args []string, stderr io.Writer) int {
	options, err := parseCodexConfigOptions(args)
	if err != nil {
		fmt.Fprintf(stderr, "ainotify: %v\n", err)
		return 1
	}

	changed, backupPath, err := configureCodexNotify(options)
	if err != nil {
		fmt.Fprintf(stderr, "ainotify: failed to configure Codex notify: %v\n", err)
		return 1
	}
	if changed {
		if backupPath != "" {
			fmt.Fprintf(stderr, "ainotify: updated %s; backup saved to %s\n", options.ConfigPath, backupPath)
		} else {
			fmt.Fprintf(stderr, "ainotify: created %s\n", options.ConfigPath)
		}
	} else {
		fmt.Fprintf(stderr, "ainotify: Codex notify already configured in %s\n", options.ConfigPath)
	}

	return 0
}

func parseCodexConfigOptions(args []string) (CodexConfigOptions, error) {
	notifyBin, err := defaultNotifyBinPath()
	if err != nil {
		return CodexConfigOptions{}, err
	}

	options := CodexConfigOptions{
		ConfigPath: defaultCodexConfigPath,
		NotifyBin:  notifyBin,
	}

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--codex-config":
			i++
			if i >= len(args) || strings.TrimSpace(args[i]) == "" {
				return CodexConfigOptions{}, errors.New("--codex-config requires a path")
			}
			options.ConfigPath = args[i]
		case "--notify-bin":
			i++
			if i >= len(args) || strings.TrimSpace(args[i]) == "" {
				return CodexConfigOptions{}, errors.New("--notify-bin requires a path")
			}
			options.NotifyBin = args[i]
		default:
			return CodexConfigOptions{}, fmt.Errorf("unknown --config option %q", args[i])
		}
	}

	expandedConfigPath, err := expandHome(options.ConfigPath)
	if err != nil {
		return CodexConfigOptions{}, err
	}
	options.ConfigPath = expandedConfigPath

	expandedNotifyBin, err := expandHome(options.NotifyBin)
	if err != nil {
		return CodexConfigOptions{}, err
	}
	if !filepath.IsAbs(expandedNotifyBin) {
		expandedNotifyBin, err = filepath.Abs(expandedNotifyBin)
		if err != nil {
			return CodexConfigOptions{}, err
		}
	}
	options.NotifyBin = filepath.Clean(expandedNotifyBin)

	return options, nil
}

func defaultNotifyBinPath() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return executable, nil
}

func configureCodexNotify(options CodexConfigOptions) (changed bool, backupPath string, err error) {
	content, mode, existed, err := readOptionalFile(options.ConfigPath)
	if err != nil {
		return false, "", err
	}

	updated, changed, err := updateCodexNotifyConfig(content, options.NotifyBin)
	if err != nil {
		return false, "", err
	}
	if !changed {
		return false, "", nil
	}

	if err := os.MkdirAll(filepath.Dir(options.ConfigPath), 0o700); err != nil {
		return false, "", err
	}

	if existed {
		backupPath, err = backupFile(options.ConfigPath, content)
		if err != nil {
			return false, "", err
		}
	} else {
		mode = 0o600
	}

	if err := os.WriteFile(options.ConfigPath, []byte(updated), mode); err != nil {
		return false, "", err
	}

	return true, backupPath, nil
}

func readOptionalFile(path string) (content string, mode os.FileMode, existed bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", 0o600, false, nil
		}
		return "", 0, false, err
	}

	info, err := os.Stat(path)
	if err != nil {
		return "", 0, false, err
	}

	return string(data), info.Mode().Perm(), true, nil
}

func backupFile(path string, content string) (string, error) {
	backupPath := path + "." + now().Format("20060102-150405") + ".bak"
	for i := 1; ; i++ {
		if _, err := os.Stat(backupPath); errors.Is(err, os.ErrNotExist) {
			break
		}
		backupPath = fmt.Sprintf("%s.%s.%d.bak", path, now().Format("20060102-150405"), i)
	}
	if err := os.WriteFile(backupPath, []byte(content), 0o600); err != nil {
		return "", err
	}
	return backupPath, nil
}

func updateCodexNotifyConfig(content string, notifyBin string) (string, bool, error) {
	lines := strings.SplitAfter(content, "\n")
	if content == "" {
		lines = nil
	}

	notifyLineIndex := -1
	notifyLine := ""
	for i, line := range lines {
		if isNotifyAssignment(line) {
			if notifyLineIndex >= 0 {
				return "", false, errors.New("multiple notify entries found")
			}
			notifyLineIndex = i
			notifyLine = line
		}
	}

	newNotifyLine := encodeNotifyLine([]string{notifyBin})
	if notifyLineIndex < 0 {
		updated := content
		if updated != "" && !strings.HasSuffix(updated, "\n") {
			updated += "\n"
		}
		updated += newNotifyLine + "\n"
		return updated, true, nil
	}

	values, err := parseNotifyLine(notifyLine)
	if err != nil {
		return "", false, err
	}

	updatedValues, changed, err := updateNotifyValues(values, notifyBin)
	if err != nil {
		return "", false, err
	}
	if !changed {
		return content, false, nil
	}

	lineEnding := ""
	if strings.HasSuffix(notifyLine, "\n") {
		lineEnding = "\n"
	}
	lines[notifyLineIndex] = encodeNotifyLine(updatedValues) + lineEnding
	return strings.Join(lines, ""), true, nil
}

func isNotifyAssignment(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return false
	}
	if !strings.HasPrefix(trimmed, "notify") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, "notify"))
	return strings.HasPrefix(rest, "=")
}

func parseNotifyLine(line string) ([]string, error) {
	_, rawValue, ok := strings.Cut(line, "=")
	if !ok {
		return nil, errors.New("invalid notify entry")
	}
	return parseTomlStringArray(strings.TrimSpace(rawValue))
}

func updateNotifyValues(values []string, notifyBin string) ([]string, bool, error) {
	if len(values) == 1 && samePath(values[0], notifyBin) {
		return values, false, nil
	}

	if len(values) > 0 && isSkyComputerUseClient(values[0]) {
		previousIndex := findArg(values, "--previous-notify")
		if previousIndex >= 0 {
			if previousIndex+1 >= len(values) {
				return nil, false, errors.New("SkyComputerUseClient --previous-notify has no value")
			}

			previousNotify, err := parsePreviousNotify(values[previousIndex+1])
			if err != nil {
				return nil, false, err
			}
			if containsPath(previousNotify, notifyBin) {
				return values, false, nil
			}

			previousNotify = append(previousNotify, notifyBin)
			values[previousIndex+1] = encodePreviousNotify(previousNotify)
			return values, true, nil
		}

		values = append(values, "--previous-notify", encodePreviousNotify([]string{notifyBin}))
		return values, true, nil
	}

	return nil, false, errors.New("unsupported existing notify; refuse to overwrite it automatically")
}

func parseTomlStringArray(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if strings.HasSuffix(raw, "\n") {
		raw = strings.TrimSpace(raw)
	}
	if !strings.HasPrefix(raw, "[") || !strings.HasSuffix(raw, "]") {
		return nil, errors.New("notify must be a single-line TOML string array")
	}

	var values []string
	i := 1
	for {
		i = skipSpaces(raw, i)
		if i >= len(raw) {
			return nil, errors.New("unterminated notify array")
		}
		if raw[i] == ']' {
			return values, nil
		}
		if raw[i] != '"' {
			return nil, errors.New("notify array must contain quoted strings")
		}

		start := i
		i++
		escaped := false
		for ; i < len(raw); i++ {
			if escaped {
				escaped = false
				continue
			}
			if raw[i] == '\\' {
				escaped = true
				continue
			}
			if raw[i] == '"' {
				break
			}
		}
		if i >= len(raw) {
			return nil, errors.New("unterminated notify string")
		}

		value, err := strconv.Unquote(raw[start : i+1])
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		i++

		i = skipSpaces(raw, i)
		if i >= len(raw) {
			return nil, errors.New("unterminated notify array")
		}
		if raw[i] == ',' {
			i++
			continue
		}
		if raw[i] == ']' {
			return values, nil
		}
		return nil, errors.New("invalid notify array separator")
	}
}

func skipSpaces(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return i
}

func encodeNotifyLine(values []string) string {
	quoted := make([]string, 0, len(values))
	for _, value := range values {
		quoted = append(quoted, strconv.Quote(value))
	}
	return "notify = [" + strings.Join(quoted, ", ") + "]"
}

func parsePreviousNotify(raw string) ([]string, error) {
	var values []string
	if err := json.Unmarshal([]byte(raw), &values); err != nil {
		return nil, fmt.Errorf("invalid SkyComputerUseClient --previous-notify JSON: %w", err)
	}
	return values, nil
}

func encodePreviousNotify(values []string) string {
	body, _ := json.Marshal(values)
	return string(body)
}

func findArg(values []string, needle string) int {
	for i, value := range values {
		if value == needle {
			return i
		}
	}
	return -1
}

func containsPath(values []string, path string) bool {
	for _, value := range values {
		if samePath(value, path) {
			return true
		}
	}
	return false
}

func samePath(a string, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b)
}

func isSkyComputerUseClient(path string) bool {
	return strings.Contains(filepath.Base(path), "SkyComputerUseClient")
}

func resolveDingTalkConfig() (DingTalkConfig, error) {
	fileValues, err := readEnvFile(configPath)
	if err != nil {
		return DingTalkConfig{}, err
	}

	// webhook 兼容历史键名；DING_SECTOKEN 只用于钉钉加签，不参与日志输出。
	webhook, source := resolveValue(fileValues, webhookKeys)
	secret, _ := resolveValue(fileValues, []string{"DING_SECTOKEN"})
	summaryMaxChars := resolveSummaryMaxChars(fileValues)
	filterInternalTitleTurns, filterInternalTitleTurnsInvalid := resolveFilterInternalTitleTurns(fileValues)

	return DingTalkConfig{
		Webhook:                         webhook,
		Secret:                          secret,
		Source:                          source,
		SummaryMaxChars:                 summaryMaxChars,
		FilterInternalTitleTurns:        filterInternalTitleTurns,
		FilterInternalTitleTurnsInvalid: filterInternalTitleTurnsInvalid,
	}, nil
}

func resolveWebhook() (webhook string, source string, err error) {
	config, err := resolveDingTalkConfig()
	if err != nil {
		return "", "", err
	}
	return config.Webhook, config.Source, nil
}

func resolveValue(fileValues map[string]string, keys []string) (value string, source string) {
	// 配置文件优先，便于用户不重启 Codex 就切换 webhook 或加签密钥。
	for _, key := range keys {
		if value := strings.TrimSpace(fileValues[key]); value != "" {
			return value, configPath + ":" + key
		}
	}

	for _, key := range keys {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return value, "env:" + key
		}
	}

	return "", ""
}

func resolveSummaryMaxChars(fileValues map[string]string) int {
	raw, _ := resolveValue(fileValues, []string{"SUMMARY_MAX_CHARS"})
	if raw == "" {
		return defaultSummaryMaxChars
	}

	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return defaultSummaryMaxChars
	}
	return clampSummaryMaxChars(value)
}

func resolveFilterInternalTitleTurns(fileValues map[string]string) (enabled bool, invalid bool) {
	raw, configured := fileValues[filterInternalTitleTurnsKey]
	if !configured {
		raw, configured = os.LookupEnv(filterInternalTitleTurnsKey)
	}
	if !configured {
		return defaultFilterInternalTitleTurns, false
	}

	enabled, err := strconv.ParseBool(strings.TrimSpace(raw))
	if err != nil {
		return false, true
	}
	return enabled, false
}

func clampSummaryMaxChars(value int) int {
	if value < minSummaryMaxChars {
		return minSummaryMaxChars
	}
	if value > maxSummaryMaxChars {
		return maxSummaryMaxChars
	}
	return value
}

func readEnvFile(path string) (map[string]string, error) {
	result := make(map[string]string)

	expanded, err := expandHome(path)
	if err != nil {
		return result, err
	}

	file, err := os.Open(expanded)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return result, nil
		}
		return result, err
	}
	defer file.Close()

	return readEnv(file)
}

func readEnv(reader io.Reader) (map[string]string, error) {
	result := make(map[string]string)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		result[key] = unquoteEnvValue(strings.TrimSpace(value))
	}

	if err := scanner.Err(); err != nil {
		return result, err
	}

	return result, nil
}

type atomicFileOps struct {
	readFile func(string) ([]byte, error)
	lstat    func(string) (os.FileInfo, error)
	openFile func(string, int, os.FileMode) (*os.File, error)
	rename   func(string, string) error
	chmod    func(string, os.FileMode) error
	remove   func(string) error
}

var defaultAtomicFileOps = atomicFileOps{
	readFile: os.ReadFile,
	lstat:    os.Lstat,
	openFile: os.OpenFile,
	rename:   os.Rename,
	chmod:    os.Chmod,
	remove:   os.Remove,
}

func setFilterEnabled(path string, enabled bool) (string, error) {
	return setFilterEnabledWithOps(path, enabled, defaultAtomicFileOps)
}

func setFilterEnabledWithOps(path string, enabled bool, ops atomicFileOps) (backupPath string, err error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("empty config path")
	}

	original, existed, err := readRegularFileIfExists(path, ops)
	if err != nil {
		return "", err
	}
	updated := replaceFilterAssignment(original, enabled)
	dir, base := filepath.Dir(path), filepath.Base(path)

	if existed {
		backupPath, err = createAndWriteExclusive(dir, "."+base+".filter-backup.", original, ops)
		if err != nil {
			return "", err
		}
	}

	tempPath, err := createAndWriteExclusive(dir, "."+base+".filter-new.", updated, ops)
	if err != nil {
		return backupPath, err
	}
	tempOwned := true
	defer func() {
		if tempOwned {
			_ = ops.remove(tempPath)
		}
	}()

	if err := ops.rename(tempPath, path); err != nil {
		return backupPath, err
	}
	tempOwned = false
	if err := ops.chmod(path, 0o600); err != nil {
		return backupPath, restoreFilterConfig(path, backupPath, existed, ops, err)
	}
	verified, err := ops.readFile(path)
	if err != nil || !containsFilterState(verified, enabled) {
		if err == nil {
			err = errors.New("filter verification failed")
		}
		return backupPath, restoreFilterConfig(path, backupPath, existed, ops, err)
	}
	return backupPath, nil
}

func readRegularFileIfExists(path string, ops atomicFileOps) ([]byte, bool, error) {
	info, err := ops.lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, errors.New("filter config is not a regular file")
	}
	content, err := ops.readFile(path)
	return content, true, err
}

func createAndWriteExclusive(dir, prefix string, content []byte, ops atomicFileOps) (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		suffixBytes := make([]byte, 8)
		if _, err := rand.Read(suffixBytes); err != nil {
			return "", err
		}
		path := filepath.Join(dir, prefix+hex.EncodeToString(suffixBytes))
		file, err := ops.openFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := writeSyncClose(file, content); err != nil {
			_ = ops.remove(path)
			return "", err
		}
		return path, nil
	}
	return "", errors.New("unable to create unique sibling file")
}

func writeSyncClose(file *os.File, content []byte) error {
	if _, err := file.Write(content); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func restoreFilterConfig(path, backupPath string, existed bool, ops atomicFileOps, cause error) error {
	if !existed {
		if err := ops.remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%w; failed to remove unverified config", cause)
		}
		return cause
	}

	original, err := ops.readFile(backupPath)
	if err != nil {
		return fmt.Errorf("%w; failed to read backup", cause)
	}
	restorePath, err := createAndWriteExclusive(filepath.Dir(path), "."+filepath.Base(path)+".filter-restore.", original, ops)
	if err != nil {
		return fmt.Errorf("%w; failed to prepare restore", cause)
	}
	restoreOwned := true
	defer func() {
		if restoreOwned {
			_ = ops.remove(restorePath)
		}
	}()
	if err := ops.rename(restorePath, path); err != nil {
		return fmt.Errorf("%w; failed to restore config", cause)
	}
	restoreOwned = false
	if err := ops.chmod(path, 0o600); err != nil {
		return fmt.Errorf("%w; restored config mode verification failed", cause)
	}
	return cause
}

func replaceFilterAssignment(original []byte, enabled bool) []byte {
	lines := strings.SplitAfter(string(original), "\n")
	var builder strings.Builder
	replaced := false
	assignment := filterInternalTitleTurnsKey + "=" + strconv.FormatBool(enabled)
	for _, line := range lines {
		if !isFilterAssignment(line) {
			builder.WriteString(line)
			continue
		}
		if replaced {
			continue
		}
		replaced = true
		ending := ""
		if strings.HasSuffix(line, "\r\n") {
			ending = "\r\n"
		} else if strings.HasSuffix(line, "\n") {
			ending = "\n"
		}
		builder.WriteString(assignment + ending)
	}
	if replaced {
		return []byte(builder.String())
	}
	if len(original) == 0 {
		return []byte(assignment + "\n")
	}
	if strings.HasSuffix(string(original), "\n") {
		builder.WriteString(assignment + "\n")
	} else {
		builder.WriteString("\n" + assignment)
	}
	return []byte(builder.String())
}

func isFilterAssignment(line string) bool {
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return false
	}
	line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
	key, _, ok := strings.Cut(line, "=")
	return ok && strings.TrimSpace(key) == filterInternalTitleTurnsKey
}

func containsFilterState(content []byte, wantEnabled bool) bool {
	values, err := readEnv(bytes.NewReader(content))
	if err != nil {
		return false
	}
	raw, ok := values[filterInternalTitleTurnsKey]
	if !ok {
		return false
	}
	enabled, err := strconv.ParseBool(strings.TrimSpace(raw))
	return err == nil && enabled == wantEnabled
}

func expandHome(path string) (string, error) {
	if path == "~" {
		return os.UserHomeDir()
	}
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return home + path[1:], nil
	}
	return path, nil
}

func unquoteEnvValue(value string) string {
	if len(value) < 2 {
		return value
	}

	first := value[0]
	last := value[len(value)-1]
	if first == '"' && last == '"' {
		unquoted, err := strconv.Unquote(value)
		if err == nil {
			return unquoted
		}
		return value[1 : len(value)-1]
	}
	if first == '\'' && last == '\'' {
		return value[1 : len(value)-1]
	}
	return value
}

func buildMessage(notification CodexNotification, summaryMaxChars int) string {
	summary := strings.TrimSpace(notification.LastAssistantMessage)
	if summary == "" {
		summary = "Codex 已完成本轮任务。"
	}

	cwd := valueOrDash(notification.CWD)
	project := projectName(notification.CWD)
	threadID := valueOrDash(notification.ThreadID)
	turnID := valueOrDash(notification.TurnID)

	// 手机通知优先展示项目名和摘要，完整路径与 ID 放在后面供追踪。
	return fmt.Sprintf(
		"Codex 任务完成\n项目：%s\n摘要：%s\n目录：%s\n线程：%s\n轮次：%s",
		project,
		truncateRunes(summary, clampSummaryMaxChars(summaryMaxChars)),
		cwd,
		threadID,
		turnID,
	)
}

func projectName(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return "-"
	}
	base := filepath.Base(filepath.Clean(cwd))
	if base == "." || base == string(filepath.Separator) {
		return "-"
	}
	return base
}

func valueOrDash(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	return value
}

func truncateRunes(s string, max int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= max {
		return string(runes)
	}
	return string(runes[:max]) + "..."
}

func sendDingTalkText(config DingTalkConfig, text string) error {
	payload := map[string]any{
		"msgtype": "text",
		"text": map[string]string{
			"content": text,
		},
		"at": map[string]any{
			"isAtAll": false,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}

	webhook, err := signedWebhookURL(config)
	if err != nil {
		return errors.New("invalid DingTalk webhook URL")
	}

	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Post(webhook, "application/json; charset=utf-8", bytes.NewReader(body))
	if err != nil {
		return errors.New("DingTalk request failed")
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("HTTP %s", resp.Status)
	}

	var dingtalkResp DingTalkResponse
	if err := json.Unmarshal(respBody, &dingtalkResp); err == nil && dingtalkResp.ErrCode != 0 {
		return fmt.Errorf("DingTalk errcode=%d errmsg=%s", dingtalkResp.ErrCode, dingtalkResp.ErrMsg)
	}

	return nil
}

func signedWebhookURL(config DingTalkConfig) (string, error) {
	webhook := strings.TrimSpace(config.Webhook)
	secret := strings.TrimSpace(config.Secret)
	if secret == "" {
		return webhook, nil
	}

	parsed, err := url.Parse(webhook)
	if err != nil {
		return "", err
	}

	timestamp := strconv.FormatInt(now().UnixMilli(), 10)
	sign, err := buildDingTalkSign(timestamp, secret)
	if err != nil {
		return "", err
	}

	// 钉钉加签要求 timestamp 与 sign 拼在 webhook query 中；这里用 net/url 避免破坏已有 access_token。
	query := parsed.Query()
	query.Set("timestamp", timestamp)
	query.Set("sign", sign)
	parsed.RawQuery = query.Encode()

	return parsed.String(), nil
}

func buildDingTalkSign(timestamp string, secret string) (string, error) {
	if timestamp == "" || secret == "" {
		return "", errors.New("missing timestamp or DingTalk secret")
	}

	// 钉钉官方规则：用 timestamp + "\n" + secret 作为签名串，secret 作为 HMAC-SHA256 key。
	stringToSign := timestamp + "\n" + secret
	mac := hmac.New(sha256.New, []byte(secret))
	if _, err := mac.Write([]byte(stringToSign)); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}
