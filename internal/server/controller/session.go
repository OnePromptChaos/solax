package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func ListSessionInputs(c *gin.Context) {
	ins, err := service.SessionInputs(c.Request.Context(), middleware.Actor(c), c.Param("session"))
	if ins == nil {
		ins = []protocol.PendingInput{}
	}
	reply(c, http.StatusOK, ins, err)
}

func CancelSessionInput(c *gin.Context) {
	err := service.CancelSessionInput(c.Request.Context(), middleware.Actor(c), c.Param("session"), c.Param("input"))
	reply(c, http.StatusNoContent, nil, err)
}

func SteerSessionInput(c *gin.Context) {
	err := service.SteerSessionInput(c.Request.Context(), middleware.Actor(c), c.Param("session"), c.Param("input"))
	reply(c, http.StatusNoContent, nil, err)
}
