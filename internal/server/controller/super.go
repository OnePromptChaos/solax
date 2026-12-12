package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func ListSuperChats(c *gin.Context) {
	chats, err := service.SuperChats(c.Request.Context(), middleware.Actor(c))
	reply(c, http.StatusOK, chats, err)
}

func DefaultSuperChat(c *gin.Context) {
	ch, err := service.DefaultSuperChat(c.Request.Context(), middleware.Actor(c))
	reply(c, http.StatusOK, ch, err)
}

func CreateSuperChat(c *gin.Context) {
	var r protocol.CreateChatRequest
	if c.Request.ContentLength > 0 && !bind(c, &r) {
		return
	}
	ch, err := service.CreateChat(c.Request.Context(), middleware.Actor(c), r.Title)
	reply(c, http.StatusCreated, model.WireChat(ch), err)
}

func RenameSuperChat(c *gin.Context) {
	var r protocol.RenameChatRequest
	if !bind(c, &r) {
		return
	}
	ch, err := service.RenameChat(c.Request.Context(), middleware.Actor(c), c.Param("chat"), r.Title)
	reply(c, http.StatusOK, ch, err)
}

func ListSuperMessages(c *gin.Context) {
	var q protocol.SuperMessagesQuery
	if !bindQuery(c, &q) {
		return
	}
	var (
		ms  []model.Message
		err error
	)
	if q.Latest {
		ms, err = service.LatestSuperMessages(c.Request.Context(), middleware.Actor(c), q.ChatID, q.Limit)
	} else {
		ms, err = service.SuperMessages(c.Request.Context(), middleware.Actor(c), q.ChatID, q.Since, q.Limit)
	}
	reply(c, http.StatusOK, mapAll(ms, model.WireMessage), err)
}

func SendToSuper(c *gin.Context) {
	var r protocol.TextRequest
	if !bind(c, &r) {
		return
	}
	m, err := service.SendToSuperChat(c.Request.Context(), middleware.Actor(c), r.ChatID, r.Text, protocol.InputMode(r.Mode))
	reply(c, http.StatusCreated, model.WireMessage(m), err)
}

func InterruptSuper(c *gin.Context) {
	err := service.InterruptSuperChat(c.Request.Context(), middleware.Actor(c), c.Query("chat_id"))
	reply(c, http.StatusNoContent, nil, err)
}

func SuperReply(c *gin.Context) {
	var r protocol.TextRequest
	if !bind(c, &r) {
		return
	}
	m, err := service.SuperReply(c.Request.Context(), middleware.Actor(c), r.Text)
	reply(c, http.StatusCreated, model.WireMessage(m), err)
}
