package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/nikpsov/keenloom/internal/accounts"
	"github.com/nikpsov/keenloom/internal/extension"
	"github.com/nikpsov/keenloom/internal/turnbroker"
)

type AccountHandlers struct {
	vault  *accounts.Vault
	broker *turnbroker.Broker
	vkQR   *turnbroker.VKQRManager
	sse    *SSEHub
}

func NewAccountHandlers(vault *accounts.Vault, broker *turnbroker.Broker, sse *SSEHub) *AccountHandlers {
	return &AccountHandlers{
		vault:  vault,
		broker: broker,
		vkQR:   turnbroker.NewVKQRManager(nil),
		sse:    sse,
	}
}

func (h *AccountHandlers) List(w http.ResponseWriter, _ *http.Request) {
	if h.vault == nil {
		writeJSON(w, http.StatusOK, []accounts.AccountMeta{})
		return
	}
	writeJSON(w, http.StatusOK, h.vault.List())
}

// Import принимает:
// 1) VK access_token (`{id, label, token}`) от расширения,
// 2) MAX/MRTT record (`{id, label, record: {...}}`) от расширения или ручной вставки JSON,
// 3) VK cookie (`{id, label, remixsid}`) — обменивается на web_token через login.vk.ru.
func (h *AccountHandlers) Import(w http.ResponseWriter, r *http.Request) {
	if h.vault == nil || h.broker == nil {
		writeError(w, http.StatusServiceUnavailable, "хранилище аккаунтов не инициализировано", "UNAVAILABLE")
		return
	}
	var req struct {
		ID       string                  `json:"id"`
		Label    string                  `json:"label"`
		Token    string                  `json:"token"`
		Cookies  string                  `json:"cookies"`
		RemixSID string                  `json:"remixsid"`
		Record   *accounts.AccountSecret `json:"record"`
		RawText  string                  `json:"rawText"`
		SkipTest bool                    `json:"skipTest"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON", "BAD_REQUEST")
		return
	}

	var sec accounts.AccountSecret
	switch {
	case req.Record != nil:
		sec = *req.Record
	case strings.TrimSpace(req.Token) != "":
		sec = accounts.AccountSecret{
			Transport: "vk",
			Token:     strings.TrimSpace(req.Token),
			Cookies:   strings.TrimSpace(req.Cookies),
		}
	case strings.TrimSpace(req.RemixSID) != "":
		rawCookie := strings.TrimSpace(req.RemixSID)
		tok, err := h.broker.ExchangeVKRemixSID(r.Context(), rawCookie)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error(), "VK_EXCHANGE_FAILED")
			return
		}
		if !strings.Contains(rawCookie, "=") {
			rawCookie = "remixsid=" + rawCookie
		}
		sec = accounts.AccountSecret{Transport: "vk", Token: tok, Cookies: rawCookie}
	case strings.TrimSpace(req.RawText) != "":
		raw := strings.TrimSpace(req.RawText)
		if strings.HasPrefix(raw, "{") {
			if err := json.Unmarshal([]byte(raw), &sec); err != nil {
				writeError(w, http.StatusBadRequest, "не удалось разобрать JSON аккаунта: "+err.Error(), "BAD_JSON")
				return
			}
		} else if strings.Contains(raw, "remixsid=") || strings.HasPrefix(raw, "vk1.") {
			if strings.HasPrefix(raw, "vk1.") {
				sec = accounts.AccountSecret{Transport: "vk", Token: raw}
			} else {
				tok, err := h.broker.ExchangeVKRemixSID(r.Context(), raw)
				if err != nil {
					writeError(w, http.StatusBadRequest, err.Error(), "VK_EXCHANGE_FAILED")
					return
				}
				sec = accounts.AccountSecret{Transport: "vk", Token: tok, Cookies: raw}
			}
		} else {
			writeError(w, http.StatusBadRequest, "ожидается JSON MRTT/wdtt-panel, VK токен (vk1...) или remixsid=...", "BAD_FORMAT")
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "не переданы данные аккаунта", "BAD_REQUEST")
		return
	}

	meta, err := h.vault.Save(req.ID, req.Label, sec)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "SAVE_FAILED")
		return
	}

	if !req.SkipTest {
		if checkedMeta, _, cerr := h.broker.CheckAccount(r.Context(), meta.ID); cerr == nil {
			meta = checkedMeta
		} else {
			meta, _ = h.vault.GetMeta(meta.ID)
		}
	}

	h.sse.Publish("account.state", meta)
	writeJSON(w, http.StatusOK, meta)
}

func (h *AccountHandlers) Check(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	meta, lease, err := h.broker.CheckAccount(r.Context(), id)
	if errors.Is(err, accounts.ErrNotFound) {
		writeError(w, http.StatusNotFound, "аккаунт не найден", "NOT_FOUND")
		return
	}
	h.sse.Publish("account.state", meta)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"account": meta,
			"ok":      false,
			"error":   err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": meta,
		"ok":      true,
		"urls":    lease.URLs,
	})
}

func (h *AccountHandlers) TestVKTeams(w http.ResponseWriter, r *http.Request) {
	lease, err := h.broker.AcquireVKTeams(r.Context(), true)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"urls":      lease.URLs,
		"expiresAt": lease.ExpiresAt,
	})
}

func (h *AccountHandlers) Patch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON", "BAD_REQUEST")
		return
	}
	meta, err := h.vault.Rename(id, req.Label)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, accounts.ErrNotFound) {
			status = http.StatusNotFound
		}
		writeError(w, status, err.Error(), "RENAME_FAILED")
		return
	}
	h.sse.Publish("account.state", meta)
	writeJSON(w, http.StatusOK, meta)
}

func (h *AccountHandlers) Delete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := h.vault.Delete(id); err != nil {
		if errors.Is(err, accounts.ErrNotFound) {
			writeError(w, http.StatusNotFound, "аккаунт не найден", "NOT_FOUND")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error(), "DELETE_FAILED")
		return
	}
	h.sse.Publish("account.deleted", map[string]string{"id": id})
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func (h *AccountHandlers) VKQRStart(w http.ResponseWriter, r *http.Request) {
	if h.vault == nil || h.vkQR == nil {
		writeError(w, http.StatusServiceUnavailable, "хранилище аккаунтов не инициализировано", "UNAVAILABLE")
		return
	}
	var req struct {
		Label    string `json:"label"`
		TargetID string `json:"targetId"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)

	hostname, _ := os.Hostname()
	devName := "keenloom"
	if hostname != "" {
		devName = "keenloom (" + hostname + ")"
	}
	res, err := h.vkQR.Start(r.Context(), req.Label, req.TargetID, devName)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "VK_QR_START_FAILED")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *AccountHandlers) VKQRPoll(w http.ResponseWriter, r *http.Request) {
	if h.vault == nil || h.broker == nil || h.vkQR == nil {
		writeError(w, http.StatusServiceUnavailable, "хранилище аккаунтов не инициализировано", "UNAVAILABLE")
		return
	}
	sid := r.PathValue("sid")
	res, err := h.vkQR.Poll(r.Context(), sid)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "VK_QR_POLL_FAILED")
		return
	}
	if res.Status != "confirmed" {
		writeJSON(w, http.StatusOK, res)
		return
	}
	h.finishVKQRConfirmed(w, r, res)
}

func (h *AccountHandlers) VKQRValidate(w http.ResponseWriter, r *http.Request) {
	if h.vault == nil || h.broker == nil || h.vkQR == nil {
		writeError(w, http.StatusServiceUnavailable, "хранилище аккаунтов не инициализировано", "UNAVAILABLE")
		return
	}
	sid := r.PathValue("sid")
	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON", "BAD_REQUEST")
		return
	}

	res, err := h.vkQR.ValidateCode(r.Context(), sid, req.Code)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error(), "VK_QR_VALIDATE_FAILED")
		return
	}
	if res.Status == "ok" {
		if pollRes, perr := h.vkQR.Poll(r.Context(), sid); perr == nil && pollRes.Status == "confirmed" {
			h.finishVKQRConfirmed(w, r, pollRes)
			return
		}
	}
	writeJSON(w, http.StatusOK, res)
}

func (h *AccountHandlers) finishVKQRConfirmed(w http.ResponseWriter, r *http.Request, res turnbroker.VKQRPollResult) {
	label := res.Label
	if label == "" {
		if res.UserID > 0 {
			label = fmt.Sprintf("VK #%d", res.UserID)
		} else {
			label = "VK (QR)"
		}
	}
	meta, err := h.vault.Save(res.TargetID, label, accounts.AccountSecret{
		Transport: "vk",
		Token:     res.Token,
		Cookies:   res.Cookies,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "ошибка сохранения аккаунта: "+err.Error(), "SAVE_FAILED")
		return
	}
	if checkedMeta, _, cerr := h.broker.CheckAccount(r.Context(), meta.ID); cerr == nil {
		meta = checkedMeta
	} else {
		meta, _ = h.vault.GetMeta(meta.ID)
	}
	h.sse.Publish("account.state", meta)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "confirmed",
		"message": "Аккаунт VK добавлен",
		"account": meta,
	})
}

func (h *AccountHandlers) DownloadExtension(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.URL.Query().Get("origin"))
	if origin == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		origin = scheme + "://" + r.Host
	}
	zipBytes, err := extension.BuildZip(origin)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error(), "BAD_ORIGIN")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="keenloom-login.zip"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
}
