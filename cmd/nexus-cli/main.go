package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"
)

const maxResponseBytes = 4 << 20

type response struct {
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	RowsAffected int      `json:"rows_affected"`
	Error        string   `json:"error"`
}

type client struct {
	baseURL string
	http    *http.Client
}

func main() {
	baseURL := flag.String("url", "http://127.0.0.1:8080", "NexusDB REST API base URL")
	query := flag.String("query", "", "execute one query and exit")
	check := flag.String("check", "", "check health or ready and exit")
	flag.Parse()
	c := &client{baseURL: strings.TrimRight(*baseURL, "/"), http: &http.Client{Timeout: 30 * time.Second}}
	if *check != "" {
		c.http.Timeout = 3 * time.Second
		if err := c.check(*check); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *query != "" {
		result, err := c.query(*query)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		printResult(os.Stdout, result)
		return
	}
	if err := interactive(c, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (c *client) check(kind string) error {
	if kind != "health" && kind != "ready" {
		return fmt.Errorf("check must be health or ready")
	}
	resp, err := c.http.Get(c.baseURL + "/" + kind)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %d", kind, resp.StatusCode)
	}
	var status struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&status); err != nil {
		return err
	}
	want := "ok"
	if kind == "ready" {
		want = "ready"
	}
	if status.Status != want {
		return fmt.Errorf("unexpected %s response", kind)
	}
	return nil
}

func interactive(c *client, input io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	history := readHistory()
	var pending strings.Builder
	for {
		if pending.Len() == 0 {
			fmt.Fprint(output, "nexus> ")
		} else {
			fmt.Fprint(output, "   ... ")
		}
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if pending.Len() == 0 && strings.HasPrefix(line, "\\") {
			quit, err := command(c, line, history, output)
			if err != nil {
				fmt.Fprintln(output, "error:", err)
			}
			if quit {
				return nil
			}
			continue
		}
		if line == "" {
			continue
		}
		if pending.Len() > 0 {
			pending.WriteByte('\n')
		}
		pending.WriteString(line)
		if !strings.HasSuffix(line, ";") {
			continue
		}
		query := strings.TrimSpace(pending.String())
		pending.Reset()
		history = append(history, query)
		appendHistory(query)
		result, err := c.query(query)
		if err != nil {
			fmt.Fprintln(output, "error:", err)
			continue
		}
		printResult(output, result)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(pending.String()) != "" {
		return fmt.Errorf("incomplete query: terminate it with a semicolon")
	}
	return nil
}

func command(c *client, line string, history []string, output io.Writer) (bool, error) {
	verb, args, _ := strings.Cut(strings.TrimSpace(line), " ")
	op := strings.ToUpper(strings.TrimPrefix(verb, "\\"))
	switch op {
	case "SET", "GET", "EXISTS", "DELETE", "KEYS":
		key, value, hasValue := strings.Cut(strings.TrimSpace(args), " ")
		payload := map[string]any{"operation": op, "key": key}
		if op == "SET" {
			if !hasValue {
				return false, fmt.Errorf("usage: \\set KEY VALUE")
			}
			payload["value"] = value
		} else if hasValue {
			return false, fmt.Errorf("unexpected argument after key")
		}
		result, err := c.post("/kv", payload)
		if err != nil {
			return false, err
		}
		printResult(output, result)
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "\\q", "\\quit", "\\exit":
		return true, nil
	case "\\h", "\\help":
		fmt.Fprintln(output, "End SQL statements with a semicolon. Commands: \\help \\tables \\status \\history \\quit\nNative commands: \\set KEY VALUE, \\get KEY, \\exists KEY, \\delete KEY, \\keys [PREFIX]")
	case "\\tables":
		result, err := c.query("SHOW TABLES")
		if err != nil {
			return false, err
		}
		printResult(output, result)
	case "\\status":
		body, err := c.get("/status")
		if err != nil {
			return false, err
		}
		var value map[string]any
		if err := json.Unmarshal(body, &value); err != nil {
			return false, err
		}
		encoded, _ := json.MarshalIndent(value, "", "  ")
		fmt.Fprintln(output, string(encoded))
	case "\\history":
		for i, query := range history {
			fmt.Fprintf(output, "%4d  %s\n", i+1, query)
		}
	default:
		return false, fmt.Errorf("unknown command %q", line)
	}
	return false, nil
}

func (c *client) query(sql string) (response, error) {
	return c.post("/query", map[string]string{"query": sql})
}

func (c *client) post(path string, payload any) (response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return response{}, err
	}
	req, err := http.NewRequest(http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return response{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return response{}, fmt.Errorf("connect to NexusDB: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return response{}, err
	}
	var result response
	if err := json.Unmarshal(data, &result); err != nil {
		return response{}, fmt.Errorf("decode API response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if result.Error == "" {
			result.Error = resp.Status
		}
		return result, fmt.Errorf("%s", result.Error)
	}
	return result, nil
}

func (c *client) get(path string) ([]byte, error) {
	resp, err := c.http.Get(c.baseURL + path)
	if err != nil {
		return nil, fmt.Errorf("connect to NexusDB: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("request failed: %s", resp.Status)
	}
	return data, nil
}

func printResult(output io.Writer, result response) {
	if len(result.Columns) == 0 {
		fmt.Fprintf(output, "(%d rows affected)\n", result.RowsAffected)
		return
	}
	widths := make([]int, len(result.Columns))
	for i, column := range result.Columns {
		widths[i] = len(column)
	}
	values := make([][]string, len(result.Rows))
	for i, row := range result.Rows {
		values[i] = make([]string, len(result.Columns))
		for j := range result.Columns {
			if j < len(row) && row[j] != nil {
				values[i][j] = fmt.Sprint(row[j])
			}
			if len(values[i][j]) > widths[j] {
				widths[j] = len(values[i][j])
			}
		}
	}
	w := tabwriter.NewWriter(output, 0, 4, 2, ' ', 0)
	for i, column := range result.Columns {
		if i > 0 {
			fmt.Fprint(w, "\t")
		}
		fmt.Fprintf(w, "%s", column)
	}
	fmt.Fprintln(w)
	for _, row := range values {
		for i, value := range row {
			if i > 0 {
				fmt.Fprint(w, "\t")
			}
			fmt.Fprint(w, value)
		}
		fmt.Fprintln(w)
	}
	_ = w.Flush()
	fmt.Fprintf(output, "(%d rows)\n", len(result.Rows))
}

func historyPath() string {
	dir, err := os.UserHomeDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, ".nexusdb_history")
}

func appendHistory(query string) {
	path := historyPath()
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintln(file, query)
}

func readHistory() []string {
	path := historyPath()
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var history []string
	for scanner.Scan() {
		history = append(history, scanner.Text())
	}
	return history
}
