package router

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/server/controller"
	"github.com/austiecodes/solax/internal/server/desktop"
	"github.com/austiecodes/solax/internal/server/middleware"
	"github.com/austiecodes/solax/pkg/protocol"
)

func New(daemon http.Handler, acp *desktop.Server) *gin.Engine {
	r := gin.New()
	r.Use(gin.Recovery())
	r.GET("/healthz", func(c *gin.Context) { c.Status(http.StatusNoContent) })

	r.GET(protocol.DaemonPath, gin.WrapH(daemon))

	r.POST("/v1/machines/enroll", middleware.RateLimit(), controller.EnrollMachine)

	v1 := r.Group("/v1", middleware.Authenticate())
	v1.GET("/acp", middleware.RequireCaller(), func(c *gin.Context) {
		acp.Serve(c.Writer, c.Request, middleware.Actor(c))
	})

	machines := v1.Group("/machines", middleware.RequireCaller())
	machines.GET("", controller.ListMachines)
	machines.POST("", middleware.RequireKind(auth.KindClient), controller.RegisterMachine)
	machines.POST("/approve", middleware.RequireKind(auth.KindClient), controller.ApproveMachine)
	machines.GET("/:machine/runtimes", middleware.RequireKind(auth.KindClient), controller.MachineRuntimeConfigs)
	machines.PUT("/:machine/runtimes/:runtime", middleware.RequireKind(auth.KindClient), controller.UpdateMachineRuntimeConfig)
	machines.POST("/:machine/directories", middleware.RequireKind(auth.KindClient), controller.MachineDirectories)
	machines.POST("/:machine/file", middleware.RequireKind(auth.KindClient), controller.MachineFile)
	machines.POST("/:machine/git/status", middleware.RequireKind(auth.KindClient), controller.MachineGitStatus)
	machines.POST("/:machine/git/diff", middleware.RequireKind(auth.KindClient), controller.MachineGitDiff)
	machines.POST("/:machine/lsp/definition", middleware.RequireKind(auth.KindClient), controller.MachineLSPDefinition)
	machines.POST("/:machine/lsp/references", middleware.RequireKind(auth.KindClient), controller.MachineLSPReferences)
	machines.POST("/:machine/lsp/implementation", middleware.RequireKind(auth.KindClient), controller.MachineLSPImplementation)
	machines.POST("/:machine/lsp/hover", middleware.RequireKind(auth.KindClient), controller.MachineLSPHover)
	machines.POST("/:machine/lsp/symbols", middleware.RequireKind(auth.KindClient), controller.MachineLSPSymbols)
	machines.POST("/:machine/lsp/diagnostics", middleware.RequireKind(auth.KindClient), controller.MachineLSPDiagnostics)
	machines.DELETE("/:machine", middleware.RequireKind(auth.KindClient), controller.RevokeMachine)
	v1.GET("/bots", controller.ListBots)
	v1.POST("/bots", middleware.RequireKind(auth.KindClient), controller.CreateBot)
	bots := v1.Group("/bots", middleware.RequireKind(auth.KindClient))
	bots.PATCH("/*bot", controller.UpdateBot)
	bots.DELETE("/*bot", controller.DeleteBot)
	v1.GET("/projects", middleware.RequireCaller(), controller.ListProjects)
	projects := v1.Group("/projects", middleware.RequireKind(auth.KindClient))
	projects.POST("", controller.CreateProject)
	projects.PATCH("/:project", controller.UpdateProject)
	projects.DELETE("/:project", controller.DeleteProject)

	tasks := v1.Group("/tasks", middleware.RequireCaller())
	tasks.GET("", controller.ListTasks)
	tasks.GET("/:task", controller.GetTask)
	sessions := v1.Group("/sessions/:session", middleware.RequireCaller())
	sessions.GET("/inputs", controller.ListSessionInputs)
	sessions.DELETE("/inputs/:input", controller.CancelSessionInput)
	sessions.POST("/inputs/:input/steer", controller.SteerSessionInput)
	workflows := v1.Group("/workflows", middleware.RequireCaller())
	workflows.GET("", controller.ListWorkflows)
	workflows.POST("/saved", middleware.RequireKind(auth.KindClient), controller.SaveWorkflow)
	workflows.GET("/:workflow", controller.GetWorkflow)
	workflows.POST("/:workflow/start", middleware.RequireKind(auth.KindClient), controller.ApproveWorkflow)

	v1.GET("/objects/:type/:id", controller.Recall)

	return r
}
