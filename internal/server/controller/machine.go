package controller

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func ListMachines(c *gin.Context) {
	a := middleware.Actor(c)
	ms, err := service.Machines(c.Request.Context(), a)
	reply(c, http.StatusOK, mapAll(ms, wireMachine), err)
}

func MachineDirectories(c *gin.Context) {
	var req protocol.DirectoryRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	list, err := service.MachineDirectories(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, list, err)
}

func MachineFile(c *gin.Context) {
	var req protocol.FileReadRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	file, err := service.MachineFile(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, file, err)
}

func MachineGitStatus(c *gin.Context) {
	var req protocol.GitStatusRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	status, err := service.MachineGitStatus(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, status, err)
}

func MachineGitDiff(c *gin.Context) {
	var req protocol.GitDiffRequest
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	diff, err := service.MachineGitDiff(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	c.Header("Cache-Control", "no-store")
	reply(c, http.StatusOK, diff, err)
}

// MachineLSPDefinition handles go-to-definition requests for a machine.
func MachineLSPDefinition(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := service.MachineLSPDefinition(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

// MachineLSPReferences handles symbol reference requests for a machine.
func MachineLSPReferences(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := service.MachineLSPReferences(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

// MachineLSPImplementation handles symbol implementation requests for a machine.
func MachineLSPImplementation(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := service.MachineLSPImplementation(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

// MachineLSPHover handles hover documentation requests for a machine.
func MachineLSPHover(c *gin.Context) {
	var req protocol.LSPPositionRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := service.MachineLSPHover(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

// MachineLSPSymbols handles document symbol requests for a machine.
func MachineLSPSymbols(c *gin.Context) {
	var req protocol.LSPDocumentRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := service.MachineLSPSymbols(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

// MachineLSPDiagnostics handles document diagnostic requests for a machine.
func MachineLSPDiagnostics(c *gin.Context) {
	var req protocol.LSPDocumentRequest
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	if !bind(c, &req) {
		return
	}
	res, err := service.MachineLSPDiagnostics(c.Request.Context(), middleware.Actor(c), c.Param("machine"), req)
	reply(c, http.StatusOK, res, err)
}

func EnrollMachine(c *gin.Context) {
	var r protocol.MachineEnrollment
	if !bind(c, &r) {
		return
	}
	m, err := service.EnrollMachine(c.Request.Context(), r.Name, r.TokenHash)
	reply(c, http.StatusOK, wireEnrolled(m), err)
}

func RegisterMachine(c *gin.Context) {
	var r protocol.MachineEnrollment
	if !bind(c, &r) {
		return
	}
	m, err := service.RegisterMachine(c.Request.Context(), middleware.Actor(c), r.Name, r.TokenHash)
	reply(c, http.StatusOK, wireEnrolled(m), err)
}

func ApproveMachine(c *gin.Context) {
	var r protocol.ApproveMachineRequest
	if !bind(c, &r) {
		return
	}
	m, err := service.ApproveMachine(c.Request.Context(), middleware.Actor(c), r.Code)
	reply(c, http.StatusOK, wireMachine(m), err)
}

func RevokeMachine(c *gin.Context) {
	reply(c, 0, nil, service.RevokeMachine(c.Request.Context(), middleware.Actor(c), c.Param("machine")))
}
