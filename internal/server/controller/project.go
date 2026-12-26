package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (h *Handler) ListProjects(c *gin.Context) {
	ps, err := h.svc.Projects(c.Request.Context(), middleware.Actor(c))
	reply(c, http.StatusOK, mapAll(ps, wireProject), err)
}

func (h *Handler) CreateProject(c *gin.Context) {
	var r protocol.CreateProjectRequest
	if !bind(c, &r) {
		return
	}
	p, err := h.svc.CreateProject(c.Request.Context(), middleware.Actor(c), service.ProjectSpec{
		Name: r.Name, Description: r.Description, Kind: model.SourceKind(r.Kind), Machine: r.Machine, Path: r.Path,
	})
	h.replyProject(c, http.StatusCreated, p, err)
}

func (h *Handler) UpdateProject(c *gin.Context) {
	var r protocol.UpdateProjectRequest
	if !bind(c, &r) {
		return
	}
	p, err := h.svc.UpdateProject(c.Request.Context(), middleware.Actor(c), c.Param("project"), service.ProjectPatch{
		Name: r.Name, Description: r.Description, Path: r.Path,
	})
	h.replyProject(c, http.StatusOK, p, err)
}

func (h *Handler) DeleteProject(c *gin.Context) {
	reply(c, http.StatusNoContent, nil, h.svc.DeleteProject(c.Request.Context(), middleware.Actor(c), c.Param("project")))
}

func (h *Handler) replyProject(c *gin.Context, code int, p model.Project, err error) {
	if err != nil {
		middleware.Abort(c, err)
		return
	}
	views, err := h.svc.Projects(c.Request.Context(), middleware.Actor(c))
	for _, v := range views {
		if v.ID == p.ID {
			reply(c, code, wireProject(v), err)
			return
		}
	}
	reply(c, code, wireProject(service.ProjectView{Project: p}), err)
}
