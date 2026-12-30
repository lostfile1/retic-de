package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func (d *Desktop) askLocalLLMAsync() {
	d.mu.Lock()
	if d.LLMBusy {
		d.mu.Unlock()
		return
	}
	prompt := strings.TrimSpace(d.LLMPrompt)
	if prompt == "" {
		prompt = "Summarize recent mesh dispatches and draft a concise <180-byte status update."
	}
	endpoint := strings.TrimSpace(d.LLMEndpoint)
	if endpoint == "" {
		endpoint = "http://127.0.0.1:8080/v1/chat/completions"
	}
	if !strings.Contains(endpoint, "/v1/") && !strings.HasSuffix(endpoint, "/completion") && !strings.HasSuffix(endpoint, "/chat") {
		endpoint = strings.TrimRight(endpoint, "/") + "/v1/chat/completions"
	}
	model := strings.TrimSpace(d.LLMModel)
	if model == "" {
		model = "local-model"
	}
	apiKey := strings.TrimSpace(d.LLMAPIKey)
	// Include context from latest LXMF message if available
	ctxMsg := ""
	if len(d.Messages) > 0 {
		m := d.Messages[0]
		ctxMsg = fmt.Sprintf("\nLatest LXMF from %s (%s): %s", m.From, m.Subject, m.Body)
	}
	ctxMsg += d.searchLocalDocsContext(prompt)
	d.LLMBusy = true
	d.LLMPrompt = ""
	d.LLMReply = []string{"Querying " + endpoint + " ..."}
	d.mu.Unlock()

	d.log.Logf("INFO", "AI query -> endpoint=%s model=%s promptLen=%d", endpoint, model, len(prompt)+len(ctxMsg))

	go func() {
		reqBody, _ := json.Marshal(map[string]any{
			"model": model,
			"messages": []map[string]string{
				{"role": "system", "content": "You are RETIC-DE, an off-grid Reticulum/LXMF radio operator assistant. Keep replies concise and low-bandwidth."},
				{"role": "user", "content": prompt + ctxMsg},
			},
			"max_tokens": 220,
		})
		httpReq, reqErr := http.NewRequest("POST", endpoint, bytes.NewReader(reqBody))
		if reqErr != nil {
			d.mu.Lock()
			d.LLMBusy = false
			d.LLMReply = []string{"Invalid AI endpoint URL: " + reqErr.Error()}
			d.mu.Unlock()
			return
		}
		httpReq.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		}
		// Disable proxy lookup so 127.0.0.1/LAN agents never route through HTTP_PROXY
		tr := &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   5 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
		}
		client := &http.Client{
			Transport: tr,
			Timeout:   60 * time.Second,
		}
		resp, err := client.Do(httpReq)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.LLMBusy = false
		if err != nil {
			d.log.Logf("WARN", "AI request failed (%s): %v", endpoint, err)
			d.LLMReply = []string{
				"AI connect error (" + endpoint + "):",
				err.Error(),
			}
			return
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			d.log.Logf("WARN", "AI HTTP %d from %s: %s", resp.StatusCode, endpoint, string(raw))
			d.LLMReply = []string{
				fmt.Sprintf("AI HTTP %d from %s:", resp.StatusCode, endpoint),
				fitTextToWidth(strings.TrimSpace(string(raw)), 12, 520),
			}
			return
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				Text string `json:"text"`
			} `json:"choices"`
			Content string `json:"content"`
		}
		if jsonErr := json.Unmarshal(raw, &parsed); jsonErr == nil {
			var replyText string
			if len(parsed.Choices) > 0 {
				replyText = parsed.Choices[0].Message.Content
				if replyText == "" {
					replyText = parsed.Choices[0].Text
				}
			} else if parsed.Content != "" {
				replyText = parsed.Content
			}
			if strings.TrimSpace(replyText) != "" {
				d.LLMReply = strings.Split(strings.TrimSpace(replyText), "\n")
				return
			}
		}
		d.LLMReply = []string{"Response: " + fitTextToWidth(string(raw), 12, 520)}
	}()
}
