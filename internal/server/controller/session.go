package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

type sessionEventsQuery struct {
	After int64 `form:"after"`
	Limit int   `form:"limit"`
}

func ListSessionEvents(c *gin.Context) {
	var q sessionEventsQuery
	if !bindQuery(c, &q) {
		return
	}
	evs, err := service.SessionEvents(c.Request.Context(), middleware.Actor(c), model.ID(c.Param("session")), q.After, q.Limit)
	if evs == nil {
		evs = []protocol.Event{}
	}
	reply(c, http.StatusOK, evs, err)
}

func ListSessionInputs(c *gin.Context) {
	ins, err := service.SessionInputs(c.Request.Context(), middleware.Actor(c), model.ID(c.Param("session")))
	if ins == nil {
		ins = []protocol.PendingInput{}
	}
	reply(c, http.StatusOK, ins, err)
}

func CancelSessionInput(c *gin.Context) {
	err := service.CancelSessionInput(c.Request.Context(), middleware.Actor(c), model.ID(c.Param("session")), model.ID(c.Param("input")))
	reply(c, http.StatusNoContent, nil, err)
}

func SteerSessionInput(c *gin.Context) {
	err := service.SteerSessionInput(c.Request.Context(), middleware.Actor(c), model.ID(c.Param("session")), model.ID(c.Param("input")))
	reply(c, http.StatusNoContent, nil, err)
}
