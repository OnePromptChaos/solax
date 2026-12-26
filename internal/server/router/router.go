package router

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/server/controller"
	"github.com/austiecodes/solax/internal/server/desktop"
	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

func New(authenticator *auth.Auth, svc *service.Service, daemon http.Handler, acp *desktop.Server) *gin.Engine {
	h := controller.New(svc)
	r := gin.New()
	r.Use(gin.Recovery())
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	r.GET(protocol.DaemonPath, gin.WrapH(daemon))

	r.POST("/v1/machines/enroll", h.EnrollMachine)

	v1 := r.Group("/v1", middleware.Authenticate(authenticator, svc))
	v1.GET("/acp", middleware.RequireCaller(), func(c *gin.Context) {
		acp.Serve(c.Writer, c.Request, middleware.Actor(c))
	})

	machines := v1.Group("/machines", middleware.RequireCaller())
	machines.GET("", h.ListMachines)
	machines.POST("", middleware.RequireKind(auth.KindClient), h.RegisterMachine)
	machines.POST("/approve", middleware.RequireKind(auth.KindClient), h.ApproveMachine)
	machines.GET("/:machine/runtimes", middleware.RequireKind(auth.KindClient), h.MachineRuntimeConfigs)
	machines.PUT("/:machine/runtimes/:runtime", middleware.RequireKind(auth.KindClient), h.UpdateMachineRuntimeConfig)
	machines.POST("/:machine/directories", middleware.RequireKind(auth.KindClient), h.MachineDirectories)
	machines.POST("/:machine/file", middleware.RequireKind(auth.KindClient), h.MachineFile)
	machines.POST("/:machine/git/status", middleware.RequireKind(auth.KindClient), h.MachineGitStatus)
	machines.POST("/:machine/git/diff", middleware.RequireKind(auth.KindClient), h.MachineGitDiff)
	machines.POST("/:machine/lsp/definition", middleware.RequireKind(auth.KindClient), h.MachineLSPDefinition)
	machines.POST("/:machine/lsp/references", middleware.RequireKind(auth.KindClient), h.MachineLSPReferences)
	machines.POST("/:machine/lsp/implementation", middleware.RequireKind(auth.KindClient), h.MachineLSPImplementation)
	machines.POST("/:machine/lsp/hover", middleware.RequireKind(auth.KindClient), h.MachineLSPHover)
	machines.POST("/:machine/lsp/symbols", middleware.RequireKind(auth.KindClient), h.MachineLSPSymbols)
	machines.POST("/:machine/lsp/diagnostics", middleware.RequireKind(auth.KindClient), h.MachineLSPDiagnostics)
	machines.DELETE("/:machine", middleware.RequireKind(auth.KindClient), h.RevokeMachine)
	v1.GET("/bots", h.ListBots)
	v1.POST("/bots", middleware.RequireKind(auth.KindClient), h.CreateBot)
	bots := v1.Group("/bots", middleware.RequireKind(auth.KindClient))
	bots.PATCH("/*bot", h.UpdateBot)
	bots.DELETE("/*bot", h.DeleteBot)
	v1.GET("/projects", middleware.RequireCaller(), h.ListProjects)
	projects := v1.Group("/projects", middleware.RequireKind(auth.KindClient))
	projects.POST("", h.CreateProject)
	projects.PATCH("/:project", h.UpdateProject)
	projects.DELETE("/:project", h.DeleteProject)

	tasks := v1.Group("/tasks", middleware.RequireCaller())
	tasks.GET("", h.ListTasks)
	tasks.GET("/:task", h.GetTask)
	sessions := v1.Group("/sessions/:session", middleware.RequireCaller())
	sessions.GET("/inputs", h.ListSessionInputs)
	sessions.DELETE("/inputs/:input", h.CancelSessionInput)
	sessions.POST("/inputs/:input/steer", h.SteerSessionInput)
	workflows := v1.Group("/workflows", middleware.RequireCaller())
	workflows.GET("", h.ListWorkflows)
	workflows.POST("/saved", middleware.RequireKind(auth.KindClient), h.SaveWorkflow)
	workflows.GET("/:workflow", h.GetWorkflow)
	workflows.POST("/:workflow/start", middleware.RequireKind(auth.KindClient), h.ApproveWorkflow)

	v1.GET("/objects/:type/:id", h.Recall)

	return r
}
