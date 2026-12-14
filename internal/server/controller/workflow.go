package controller

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func SaveWorkflow(c *gin.Context) {
	var r protocol.SaveWorkflowRequest
	if !bind(c, &r) {
		return
	}
	sw, err := service.SaveWorkflowScript(c.Request.Context(), middleware.Actor(c), r.Source)
	reply(c, http.StatusOK, model.WireSaved(sw, false), err)
}

type workflowsQuery struct {
	Limit int `form:"limit"`
}

func ListWorkflows(c *gin.Context) {
	var q workflowsQuery
	if !bindQuery(c, &q) {
		return
	}
	runs, saved, err := service.Workflows(c.Request.Context(), middleware.Actor(c), q.Limit)
	reply(c, http.StatusOK, protocol.WorkflowList{
		Saved: mapAll(saved, func(s model.SavedWorkflow) protocol.SavedWorkflow { return model.WireSaved(s, false) }),
		Runs:  mapAll(runs, func(w model.Workflow) protocol.Workflow { return model.WireWorkflow(w, nil, false) }),
	}, err)
}

func GetWorkflow(c *gin.Context) {
	ref := c.Param("workflow")
	ctx, a := c.Request.Context(), middleware.Actor(c)
	if strings.HasPrefix(ref, model.PrefixWorkflow+"_") {
		w, steps, err := service.WorkflowRun(ctx, a, ref)
		run := model.WireWorkflow(w, steps, true)
		reply(c, http.StatusOK, protocol.WorkflowItem{Run: &run}, err)
		return
	}
	sw, runs, err := service.SavedWorkflow(ctx, a, ref)
	saved := model.WireSaved(sw, true)
	reply(c, http.StatusOK, protocol.WorkflowItem{
		Saved: &saved,
		Runs:  mapAll(runs, func(w model.Workflow) protocol.Workflow { return model.WireWorkflow(w, nil, false) }),
	}, err)
}

func ApproveWorkflow(c *gin.Context) {
	var r protocol.ApproveWorkflowRequest
	if err := c.ShouldBindJSON(&r); err != nil && !errors.Is(err, io.EOF) {
		middleware.Abort(c, fmt.Errorf("%w: %v", errs.ErrInvalid, err))
		return
	}
	w, err := service.ApproveWorkflow(c.Request.Context(), middleware.Actor(c), c.Param("workflow"), r)
	reply(c, http.StatusOK, model.WireWorkflow(w, nil, false), err)
}
