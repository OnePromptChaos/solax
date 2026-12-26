package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (h *Handler) ListMachines(c *gin.Context) {
	a := middleware.Actor(c)
	ms, err := h.svc.Machines(c.Request.Context(), a)
	reply(c, http.StatusOK, mapAll(ms, wireMachine), err)
}

func (h *Handler) MachineRuntimeConfigs(c *gin.Context) {
	res, err := h.svc.MachineRuntimeConfigs(c.Request.Context(), middleware.Actor(c), c.Param("machine"))
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) UpdateMachineRuntimeConfig(c *gin.Context) {
	var req protocol.UpdateRuntimeConfigRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 128<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.UpdateMachineRuntimeConfig(c.Request.Context(), middleware.Actor(c), c.Param("machine"), protocol.Kind(c.Param("runtime")), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) MachineDirectories(c *gin.Context) {
	var req protocol.DirectoryRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	list, err := h.svc.MachineDirectories(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, list, err)
}

func (h *Handler) MachineFile(c *gin.Context) {
	var req protocol.FileReadRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	file, err := h.svc.MachineFile(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, file, err)
}

func (h *Handler) MachineGitStatus(c *gin.Context) {
	var req protocol.GitStatusRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	status, err := h.svc.MachineGitStatus(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, status, err)
}

func (h *Handler) MachineGitDiff(c *gin.Context) {
	var req protocol.GitDiffRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	diff, err := h.svc.MachineGitDiff(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, diff, err)
}

func (h *Handler) MachineLSPDefinition(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.MachineLSPDefinition(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) MachineLSPReferences(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.MachineLSPReferences(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) MachineLSPImplementation(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.MachineLSPImplementation(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) MachineLSPHover(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.MachineLSPHover(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) MachineLSPSymbols(c *gin.Context) {
	var req protocol.LSPDocumentRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.MachineLSPSymbols(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) MachineLSPDiagnostics(c *gin.Context) {
	var req protocol.LSPDocumentRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := h.svc.MachineLSPDiagnostics(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func (h *Handler) EnrollMachine(c *gin.Context) {
	var r protocol.MachineEnrollment
	if !bind(c, &r) {
		return
	}
	m, err := h.svc.EnrollMachine(c.Request.Context(), r.Name, r.TokenHash)
	reply(c, http.StatusOK, wireEnrolled(m), err)
}

func (h *Handler) RegisterMachine(c *gin.Context) {
	var r protocol.MachineEnrollment
	if !bind(c, &r) {
		return
	}
	m, err := h.svc.RegisterMachine(c.Request.Context(), middleware.Actor(c), r.Name, r.TokenHash)
	reply(c, http.StatusOK, wireEnrolled(m), err)
}

func (h *Handler) ApproveMachine(c *gin.Context) {
	var r protocol.ApproveMachineRequest
	if !bind(c, &r) {
		return
	}
	m, err := h.svc.ApproveMachine(c.Request.Context(), middleware.Actor(c), r.Code)
	reply(c, http.StatusOK, wireMachine(m), err)
}

func (h *Handler) RevokeMachine(c *gin.Context) {
	reply(c, 0, nil, h.svc.RevokeMachine(c.Request.Context(), middleware.Actor(c), c.Param("machine")))
}
