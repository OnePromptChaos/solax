package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

type tasksQuery struct {
	Limit int `form:"limit"`
}

func ListTasks(c *gin.Context) {
	var q tasksQuery
	if !bindQuery(c, &q) {
		return
	}
	a := middleware.Actor(c)
	js, err := service.Tasks(c.Request.Context(), a, q.Limit)
	if err != nil {
		middleware.Abort(c, err)
		return
	}
	machines, err := service.Machines(c.Request.Context(), a)
	if err != nil {
		middleware.Abort(c, err)
		return
	}
	names := make(map[string]string, len(machines))
	for _, m := range machines {
		names[m.ID] = m.Name
	}
	bots, projects := botNames(c), projectNames(c)
	reply(c, http.StatusOK, mapAll(js, func(j model.Task) protocol.Task {
		return model.WireTask(j, bots[string(j.BotID)], names[j.MachineID], projects[j.ProjectID])
	}), nil)
}

func GetTask(c *gin.Context) {
	j, err := service.Task(c.Request.Context(), middleware.Actor(c), c.Param("task"))
	replyTask(c, http.StatusOK, j, err)
}

func replyTask(c *gin.Context, code int, j model.Task, err error) {
	if err != nil {
		middleware.Abort(c, err)
		return
	}
	reply(c, code, service.WireTask(c.Request.Context(), j), nil)
}

func botNames(c *gin.Context) map[string]string {
	out := map[string]string{}
	views, _ := service.Bots(c.Request.Context(), middleware.Actor(c))
	for _, v := range views {
		out[v.ID] = v.Name
	}
	return out
}

func projectNames(c *gin.Context) map[string]string {
	out, _ := service.ProjectNames(c.Request.Context(), middleware.Actor(c))
	return out
}
