package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/botstage"
)

func (s *Server) authenticateBotStageMachine(w http.ResponseWriter, r *http.Request, requireIdem bool) (string, string, bool) {
	if !s.ready(w, r, s.Machines != nil && s.BotStage != nil) {
		return "", "", false
	}
	if requireIdem {
		if _, ok := s.idempotencyKey(r); !ok {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "Idempotency-Key", "reason": "missing_or_invalid_idempotency_key"})
			return "", "", false
		}
	}
	cred, ok := s.machineCredential(w, r)
	if !ok {
		return "", "", false
	}
	return cred.WorkspaceID, cred.MachineID, true
}

func (s *Server) handleClaimBotStage(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeOptionalJSON[botStageClaimRequest](s, w, r)
	if !ok {
		return
	}
	wait := 20 * time.Second
	if body.WaitSeconds != nil {
		wait = max(time.Duration(*body.WaitSeconds)*time.Second, 0)
	}
	claim, err := s.BotStage.Claim(r.Context(), wsID, machineID, wait)
	s.respondOK(w, r, map[string]any{"session": claim}, err)
}

func (s *Server) handleBotStageCommands(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, false)
	if !ok {
		return
	}
	q := r.URL.Query()
	after, _ := strconv.ParseInt(strings.TrimSpace(q.Get("after")), 10, 64)
	lastFPS, _ := strconv.Atoi(strings.TrimSpace(q.Get("fps")))
	lastWidth, _ := strconv.Atoi(strings.TrimSpace(q.Get("width")))
	lastQuality, _ := strconv.Atoi(strings.TrimSpace(q.Get("quality")))
	lastShot, _ := strconv.ParseInt(strings.TrimSpace(q.Get("screenshot_seq")), 10, 64)
	waitSecs, _ := strconv.Atoi(strings.TrimSpace(q.Get("wait")))
	wait := time.Duration(waitSecs) * time.Second
	if q.Get("wait") == "" {
		wait = 20 * time.Second
	}
	cmds, err := s.BotStage.PollCommands(r.Context(), wsID, machineID, pathParam(r, "session_id"),
		after, lastFPS, lastWidth, lastQuality, lastShot, wait)
	s.respondOK(w, r, cmds, err)
}

func (s *Server) handleBotStageFrame(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, true)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, botStageMaxFrameBody)
	rawBody, err := io.ReadAll(r.Body)
	if err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "stage_frame_body_invalid"})
		return
	}
	var upload botstage.FrameUpload
	if err := json.Unmarshal(rawBody, &upload); err != nil {
		s.fail(w, r, codeInvalidArgument, map[string]any{"reason": "stage_frame_body_invalid"})
		return
	}
	ack, err := s.BotStage.PushFrame(wsID, machineID, pathParam(r, "session_id"), upload)
	s.respondOK(w, r, ack, err)
}

func (s *Server) handleBotStageClose(w http.ResponseWriter, r *http.Request) {
	wsID, machineID, ok := s.authenticateBotStageMachine(w, r, true)
	if !ok {
		return
	}
	body, ok := decodeOptionalJSON[botStageCloseRequest](s, w, r)
	if !ok {
		return
	}
	err := s.BotStage.CloseByDaemon(wsID, machineID, pathParam(r, "session_id"), body.Reason, body.ErrorCode, body.ErrorDetail)
	s.respondOK(w, r, map[string]any{"closed": true}, err)
}

func (s *Server) signBotStageTicket(ticket botStageTicket) (string, error) {
	key := s.botStageTicketKey()
	if key == nil {
		return "", errors.New("stage ticket key is not configured")
	}
	payload, err := json.Marshal(ticket)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("podgents/bot-stage-ticket/v1:"))
	mac.Write([]byte(body))
	return body + "." + hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *Server) verifyBotStageTicket(token string) (botStageTicket, error) {
	body, signature, ok := strings.Cut(token, ".")
	if !ok || body == "" || signature == "" {
		return botStageTicket{}, errors.New("invalid ticket")
	}
	key := s.botStageTicketKey()
	if key == nil {
		return botStageTicket{}, errors.New("ticket key is not configured")
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("podgents/bot-stage-ticket/v1:"))
	mac.Write([]byte(body))
	if !hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(signature)) {
		return botStageTicket{}, errors.New("invalid ticket signature")
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil {
		return botStageTicket{}, errors.New("invalid ticket payload")
	}
	var ticket botStageTicket
	if err := json.Unmarshal(payload, &ticket); err != nil {
		return botStageTicket{}, errors.New("invalid ticket payload")
	}
	if ticket.UserID == "" || ticket.WorkspaceID == "" || ticket.AgentID == "" || !bot.ValidateBrowserSessionName(ticket.SessionName) {
		return botStageTicket{}, errors.New("invalid ticket claims")
	}
	if ticket.ExpiresAt <= s.now().Unix() {
		return botStageTicket{}, errors.New("ticket expired")
	}
	return ticket, nil
}

func (s *Server) botStageTicketKey() []byte {
	secret := s.runTokenSecret()
	if len(secret) == 0 {
		return nil
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("podgents/bot-stage-ticket/key/v1"))
	return mac.Sum(nil)
}
