package router

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/desktop"
	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

type handler struct {
	svc *service.Service
}

func New(authenticator *auth.Auth, svc *service.Service, daemon http.Handler, acp *desktop.Server) *gin.Engine {
	h := &handler{svc: svc}
	r := gin.New()
	r.Use(gin.Recovery())
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	r.GET(protocol.DaemonPath, gin.WrapH(daemon))

	r.POST("/v1/machines/enroll", h.enrollMachine)

	v1 := r.Group("/v1", middleware.Authenticate(authenticator, svc))
	v1.GET("/acp", middleware.RequireCaller(), func(c *gin.Context) {
		acp.Serve(c.Writer, c.Request, middleware.Actor(c))
	})

	machines := v1.Group("/machines", middleware.RequireCaller())
	machines.GET("", h.listMachines)
	machineAdmin := machines.Group("", middleware.RequireKind(auth.KindClient))
	machineAdmin.POST("", h.registerMachine)
	machineAdmin.POST("/approve", h.approveMachine)
	machineAdmin.GET("/:machine/runtimes", h.machineRuntimeConfigs)
	machineAdmin.PUT("/:machine/runtimes/:runtime", h.updateMachineRuntimeConfig)
	machineAdmin.POST("/:machine/directories", machinePost(32<<10, svc.MachineDirectories))
	machineAdmin.POST("/:machine/files", machinePost(32<<10, svc.ListWorkspaceFiles))
	machineAdmin.POST("/:machine/file", machinePost(32<<10, svc.MachineFile))
	machineAdmin.POST("/:machine/git/status", machinePost(32<<10, svc.MachineGitStatus))
	machineAdmin.POST("/:machine/git/diff", machinePost(32<<10, svc.MachineGitDiff))
	machineAdmin.POST("/:machine/lsp/definition", machinePost(32<<10, svc.MachineLSPDefinition))
	machineAdmin.POST("/:machine/lsp/references", machinePost(32<<10, svc.MachineLSPReferences))
	machineAdmin.POST("/:machine/lsp/implementation", machinePost(32<<10, svc.MachineLSPImplementation))
	machineAdmin.POST("/:machine/lsp/hover", machinePost(32<<10, svc.MachineLSPHover))
	machineAdmin.POST("/:machine/lsp/symbols", machinePost(32<<10, svc.MachineLSPSymbols))
	machineAdmin.POST("/:machine/lsp/diagnostics", machinePost(32<<10, svc.MachineLSPDiagnostics))
	machineAdmin.DELETE("/:machine", h.revokeMachine)

	v1.GET("/bots", h.listBots)
	bots := v1.Group("/bots", middleware.RequireKind(auth.KindClient))
	bots.POST("", h.createBot)
	bots.PATCH("/*bot", h.updateBot)
	bots.DELETE("/*bot", h.deleteBot)

	v1.GET("/projects", middleware.RequireCaller(), h.listProjects)
	projects := v1.Group("/projects", middleware.RequireKind(auth.KindClient))
	projects.POST("", h.createProject)
	projects.PATCH("/:project", h.updateProject)
	projects.DELETE("/:project", h.deleteProject)

	tasks := v1.Group("/tasks", middleware.RequireCaller())
	tasks.GET("", h.listTasks)
	tasks.GET("/:task", h.getTask)

	sessions := v1.Group("/sessions/:session", middleware.RequireCaller())
	sessions.GET("/inputs", h.listSessionInputs)
	sessions.DELETE("/inputs/:input", h.cancelSessionInput)
	sessions.POST("/inputs/:input/steer", h.steerSessionInput)

	workflows := v1.Group("/workflows", middleware.RequireCaller())
	workflows.GET("", h.listWorkflows)
	workflows.POST("/saved", middleware.RequireKind(auth.KindClient), h.saveWorkflow)
	workflows.GET("/:workflow", h.getWorkflow)
	workflows.POST("/:workflow/start", middleware.RequireKind(auth.KindClient), h.approveWorkflow)

	v1.GET("/objects/:type/:id", middleware.RequireCaller(), h.recall)

	return r
}

func (h *handler) recall(c *gin.Context) {
	obj, err := h.svc.Recall(c.Request.Context(), middleware.Actor(c), c.Param("type"), c.Param("id"))
	reply(c, http.StatusOK, obj, err)
}

func bind(c *gin.Context, v any) bool {
	if err := c.ShouldBindJSON(v); err != nil {
		middleware.Abort(c, fmt.Errorf("%w: %v", errs.ErrInvalid, err))
		return false
	}
	return true
}

func bindQuery(c *gin.Context, v any) bool {
	if err := c.ShouldBindQuery(v); err != nil {
		middleware.Abort(c, fmt.Errorf("%w: %v", errs.ErrInvalid, err))
		return false
	}
	return true
}

func reply(c *gin.Context, code int, v any, err error) {
	if err != nil {
		middleware.Abort(c, model.DBError(err))
		return
	}
	if v == nil {
		c.Status(http.StatusNoContent)
		return
	}
	c.JSON(code, v)
}
