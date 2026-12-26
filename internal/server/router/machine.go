package router

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

func machinePost[Req, Resp any](maxBytes int64, fn func(context.Context, model.Actor, string, Req) (Resp, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req Req
		c.Header("Cache-Control", "no-store")
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
		if !bind(c, &req) {
			return
		}
		res, err := fn(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
		reply(c, http.StatusOK, res, err)
	}
}

func (h *handler) listMachines(c *gin.Context) {
	a := middleware.Actor(c)
	ms, err := h.svc.Machines(c.Request.Context(), a)
	reply(c, http.StatusOK, mapAll(ms, wireMachine), err)
}

func (h *handler) machineRuntimeConfigs(c *gin.Context) {
	res, err := h.svc.MachineRuntimeConfigs(c.Request.Context(), middleware.Actor(c), c.Param("machine"))
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, res, err)
}

func (h *handler) updateMachineRuntimeConfig(c *gin.Context) {
	var req protocol.UpdateRuntimeConfigRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.UpdateMachineRuntimeConfig(c.Request.Context(), middleware.Actor(c), c.Param("machine"), protocol.Kind(c.Param("runtime")), req)
	reply(c, http.StatusOK, res, err)
}

func (h *handler) enrollMachine(c *gin.Context) {
	var r protocol.MachineEnrollment
	if !bind(c, &r) {
		return
	}
	m, err := h.svc.EnrollMachine(c.Request.Context(), r.Name, r.TokenHash)
	reply(c, http.StatusOK, wireEnrolled(m), err)
}

func (h *handler) registerMachine(c *gin.Context) {
	var r protocol.MachineEnrollment
	if !bind(c, &r) {
		return
	}
	m, err := h.svc.RegisterMachine(c.Request.Context(), middleware.Actor(c), r.Name, r.TokenHash)
	reply(c, http.StatusOK, wireEnrolled(m), err)
}

func (h *handler) approveMachine(c *gin.Context) {
	var r protocol.ApproveMachineRequest
	if !bind(c, &r) {
		return
	}
	m, err := h.svc.ApproveMachine(c.Request.Context(), middleware.Actor(c), r.Code)
	reply(c, http.StatusOK, wireMachine(m), err)
}

func (h *handler) revokeMachine(c *gin.Context) {
	reply(c, 0, nil, h.svc.RevokeMachine(c.Request.Context(), middleware.Actor(c), c.Param("machine")))
}
