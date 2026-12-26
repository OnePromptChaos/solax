package router

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
)

type tasksQuery struct {
	Limit int `form:"limit"`
}

func (h *handler) listTasks(c *gin.Context) {
	var q tasksQuery
	if !bindQuery(c, &q) {
		return
	}
	tasks, err := h.svc.Tasks(c.Request.Context(), middleware.Actor(c), q.Limit)
	reply(c, http.StatusOK, tasks, err)
}

func (h *handler) getTask(c *gin.Context) {
	j, err := h.svc.Task(c.Request.Context(), middleware.Actor(c), c.Param("task"))
	h.replyTask(c, http.StatusOK, j, err)
}

func (h *handler) replyTask(c *gin.Context, code int, j model.Task, err error) {
	if err != nil {
		middleware.Abort(c, err)
		return
	}
	reply(c, code, h.svc.WireTask(c.Request.Context(), j), nil)
}
