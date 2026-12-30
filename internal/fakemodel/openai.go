package fakemodel

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ivanhxlabs/evalspan/internal/strictjson"
)

const (
	openAIAccount = "fake-account"
	openAIEmail   = "dev@example.com"
	farFuture     = 4102444800
)

func jwt(claims map[string]any) string {
	part := func(v any) string {
		data, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(data)
	}
	return part(map[string]string{"alg": "none", "typ": "JWT"}) + "." + part(claims) + "." + part("sig")
}

func openAIClaims(exp int64, extra map[string]any) map[string]any {
	claims := map[string]any{"exp": exp, "https://api.openai.com/auth": map[string]any{
		"chatgpt_plan_type": "pro", "chatgpt_user_id": "fake-user", "chatgpt_account_id": openAIAccount,
	}}
	for k, v := range extra {
		claims[k] = v
	}
	return claims
}

func openAIAccessToken(n int, exp int64) string {
	return jwt(openAIClaims(exp, map[string]any{"gen": n}))
}

func openAIRefreshToken(n int) string { return fmt.Sprintf("fake-codex-refresh-%d", n) }

func codexRefresh(body []byte) bool {
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	return json.Unmarshal(body, &req) == nil && strings.HasPrefix(req.RefreshToken, "fake-codex-refresh-")
}

func openAITokens(n int, exp int64) map[string]any {
	return map[string]any{
		"id_token":     jwt(openAIClaims(exp, map[string]any{"email": openAIEmail})),
		"access_token": openAIAccessToken(n, exp), "refresh_token": openAIRefreshToken(n),
	}
}

func (s *Service) CodexAuth(expired bool) map[string]any {
	s.mu.Lock()
	n := s.openAIGeneration
	s.mu.Unlock()
	exp, last := int64(farFuture), "2099-01-01T00:00:00Z"
	if expired {
		exp, last = 1000, "2026-01-01T00:00:00Z"
	}
	tokens := openAITokens(n, exp)
	tokens["account_id"] = openAIAccount
	return map[string]any{"auth_mode": "chatgpt", "OPENAI_API_KEY": nil, "tokens": tokens, "last_refresh": last}
}

func (s *Service) handleOpenAI(host string, r *http.Request, body []byte) (int, string, []byte) {
	switch {
	case host == "auth.openai.com" && r.Method == http.MethodPost && r.URL.Path == "/oauth/token":
		return s.openAIRefresh(body)
	case host == "chatgpt.com" && r.Method == http.MethodGet && r.URL.Path == "/backend-api/wham/accounts/check":
		s.record(map[string]any{"kind": "other", "host": host, "method": r.Method, "path": r.URL.Path})
		return jsonReply(http.StatusOK, map[string]any{
			"accounts":         []any{map[string]any{"id": openAIAccount, "workspace_backend_origin": "NO_CONSTRAINT", "account_routing_override": "NO_CONSTRAINT", "plan_type": "pro", "structure": "personal"}},
			"account_ordering": []string{openAIAccount}, "default_account_id": openAIAccount,
		})
	case host == "chatgpt.com" && r.URL.Path == "/backend-api/codex/responses" && strings.EqualFold(r.Header.Get("Upgrade"), "websocket"):
		s.record(map[string]any{"kind": "other", "host": host, "method": r.Method, "path": r.URL.Path, "websocket": true})
		return jsonReply(http.StatusUpgradeRequired, map[string]any{"error": map[string]any{"message": "the fake model service answers over HTTPS only"}})
	case host == "chatgpt.com" && r.Method == http.MethodPost && r.URL.Path == "/backend-api/codex/responses":
		return s.responses(host, r, body)
	default:
		s.record(map[string]any{"kind": "other", "host": host, "method": r.Method, "path": r.URL.Path})
		return jsonReply(http.StatusNotFound, map[string]any{"error": map[string]any{"message": "not served by the fake model service"}})
	}
}

func (s *Service) openAIRefresh(body []byte) (int, string, []byte) {
	started := time.Now().UTC()
	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if err := strictjson.DecodeOpen(body, &req); err != nil || req.RefreshToken == "" {
		if !s.record(map[string]any{"kind": "refresh", "accepted": false, "started": started.Format(time.RFC3339Nano), "error": "invalid_request"}) {
			return jsonReply(http.StatusInternalServerError, unrecorded)
		}
		return jsonReply(http.StatusBadRequest, map[string]any{"error": map[string]any{"code": "invalid_request"}})
	}
	time.Sleep(s.cfg.RefreshDelay)
	s.mu.Lock()
	ok := req.RefreshToken == openAIRefreshToken(s.openAIGeneration)
	if ok {
		s.openAIGeneration++
	}
	n := s.openAIGeneration
	s.mu.Unlock()
	entry := map[string]any{"kind": "refresh", "accepted": ok, "started": started.Format(time.RFC3339Nano)}
	if !ok {
		entry["error"] = "refresh_token_reused"
	}
	if !s.record(entry) {
		return jsonReply(http.StatusInternalServerError, unrecorded)
	}
	if !ok {
		return jsonReply(http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": "refresh_token_reused", "message": "Refresh token already used or unknown"}})
	}
	return jsonReply(http.StatusOK, openAITokens(n, farFuture))
}

func (s *Service) responses(host string, r *http.Request, body []byte) (int, string, []byte) {
	s.mu.Lock()
	authorized := r.Header.Get("Authorization") == "Bearer "+openAIAccessToken(s.openAIGeneration, farFuture)
	refreshed := s.openAIGeneration > 1
	if host == "api.openai.com" {
		authorized = r.Header.Get("Authorization") == "Bearer "+accessToken(s.generation)
		refreshed = s.generation > 1
	}
	s.mu.Unlock()
	var req struct {
		Model *string           `json:"model"`
		Input []json.RawMessage `json:"input"`
		Tools []json.RawMessage `json:"tools"`
	}
	decodeErr := json.Unmarshal(body, &req)
	entry := map[string]any{"kind": "model", "host": host, "authorized": authorized, "refreshed": refreshed}
	if json.Valid(body) {
		entry["body"] = json.RawMessage(body)
	} else if r.Header.Get("Content-Encoding") != "" {
		entry["encoding"] = r.Header.Get("Content-Encoding")
	}
	if !s.record(entry) {
		return jsonReply(http.StatusInternalServerError, unrecorded)
	}
	if decodeErr != nil || req.Model == nil {
		return jsonReply(http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "request body must be a JSON object with a model"}})
	}
	if !authorized || s.cfg.RefuseModel {
		return jsonReply(http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": "invalid_token", "message": "invalid or expired token"}})
	}
	reply := s.cfg.Reply
	offered, err := extractOfferedTools(req.Tools, req.Input)
	if err != nil {
		return jsonReply(http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid tool declaration"}})
	}
	outputs, err := collectResponsesOutputs(req.Input)
	if err != nil {
		return jsonReply(http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid tool output"}})
	}
	codeMode := IsCodeMode(offered)
	var items []map[string]any
	if command := s.cfg.Command; command != "" && len(outputs) == 0 && (offersTool(offered, "exec_command") || codeMode) {
		items = []map[string]any{responsesToolItem(ResponsesCall{ID: "call_fake", Tool: "exec_command", Args: map[string]string{"cmd": command}}, codeMode)}
	} else if len(s.cfg.Turns) > 0 && len(offered) > 0 {
		nextTurn, _ := nextUnansweredTurn(s.cfg.Turns, func(tc ToolRequest) string { return tc.ID }, outputs)
		if len(nextTurn) > 0 {
			if !s.record(map[string]any{"kind": "tools", "issued": nextTurn}) {
				return jsonReply(http.StatusInternalServerError, unrecorded)
			}
			for _, tc := range nextTurn {
				var args any = tc.Input
				if tc.Name == "apply_patch" && len(tc.Input) == 1 {
					if patch, ok := tc.Input["patch"].(string); ok {
						args = patch
					}
				}
				items = append(items, responsesToolItem(ResponsesCall{ID: tc.ID, Tool: tc.Name, Args: args}, codeMode))
			}
		}
	}
	if len(items) == 0 {
		items = []map[string]any{{
			"type": "message", "id": "msg_fake", "role": "assistant", "status": "completed",
			"content": []any{map[string]any{"type": "output_text", "text": reply.Text, "annotations": []any{}}},
		}}
	}
	model := reply.Model
	if model == "" {
		model = *req.Model
	}
	usage := map[string]any{"input_tokens": reply.InputTokens, "output_tokens": reply.OutputTokens, "total_tokens": reply.InputTokens + reply.OutputTokens,
		"input_tokens_details": map[string]any{"cached_tokens": 0}, "output_tokens_details": map[string]any{"reasoning_tokens": 0}}
	return eventStream(responsesEvents("resp_fake", model, items, usage))
}

func offersTool(tools []OfferedTool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}
