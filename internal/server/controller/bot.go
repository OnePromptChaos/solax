package controller

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (h *Handler) ListBots(c *gin.Context) {
	bots, err := h.svc.Bots(c.Request.Context(), middleware.Actor(c))
	reply(c, http.StatusOK, mapAll(bots, wireBot), err)
}

func (h *Handler) CreateBot(c *gin.Context) {
	var r protocol.CreateBotRequest
	if !bind(c, &r) {
		return
	}
	bot, err := h.svc.CreateBot(c.Request.Context(), middleware.Actor(c), service.BotSpec{
		Machine: r.Machine, Name: r.Name, Description: r.Description, Instructions: r.Instructions, Runtime: r.Runtime,
		Model: r.Model, Effort: r.Effort, Options: r.Options, MaxConcurrent: r.MaxConcurrent,
	})
	h.replyBot(c, http.StatusCreated, bot, err)
}

func (h *Handler) UpdateBot(c *gin.Context) {
	var r protocol.UpdateBotRequest
	if !bind(c, &r) {
		return
	}
	bot, err := h.svc.UpdateBot(c.Request.Context(), middleware.Actor(c), strings.TrimPrefix(c.Param("bot"), "/"), service.BotPatch{
		Description: r.Description, Instructions: r.Instructions, Model: r.Model, Effort: r.Effort, Options: r.Options,
		MaxConcurrent: r.MaxConcurrent,
	})
	h.replyBot(c, http.StatusOK, bot, err)
}

func (h *Handler) replyBot(c *gin.Context, code int, bot model.Bot, err error) {
	if err != nil {
		middleware.Abort(c, err)
		return
	}
	views, err := h.svc.Bots(c.Request.Context(), middleware.Actor(c))
	for _, v := range views {
		if v.ID == bot.ID {
			reply(c, code, wireBot(v), err)
			return
		}
	}
	reply(c, code, wireBot(service.BotView{Bot: bot}), err)
}

func (h *Handler) DeleteBot(c *gin.Context) {
	reply(c, http.StatusNoContent, nil, h.svc.DeleteBot(c.Request.Context(), middleware.Actor(c), strings.TrimPrefix(c.Param("bot"), "/")))
}
