package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
)

func Recall(c *gin.Context) {
	obj, err := service.Recall(c.Request.Context(), middleware.Actor(c), c.Param("type"), model.ID(c.Param("id")))
	reply(c, http.StatusOK, obj, err)
}
