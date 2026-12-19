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
	v1.GET("/acp", middleware.RequireClientOrSuper(), func(c *gin.Context) {
		acp.Serve(c.Writer, c.Request, middleware.Actor(c))
	})

	machines := v1.Group("/machines", middleware.RequireClientOrSuper())
	machines.GET("", controller.ListMachines)
	machines.POST("", middleware.RequireKind(auth.KindClient), controller.RegisterMachine)
	machines.POST("/approve", middleware.RequireKind(auth.KindClient), controller.ApproveMachine)
	machines.DELETE("/:machine", middleware.RequireKind(auth.KindClient), controller.RevokeMachine)
	v1.GET("/agents", controller.ListAgents)
	v1.POST("/agents", middleware.RequireClientOrSuper(), controller.CreateAgent)
	agents := v1.Group("/agents", middleware.RequireKind(auth.KindClient))
	agents.PATCH("/*agent", controller.UpdateAgent)
	agents.DELETE("/*agent", controller.DeleteAgent)
	v1.GET("/projects", middleware.RequireClientOrSuper(), controller.ListProjects)
	projects := v1.Group("/projects", middleware.RequireKind(auth.KindClient))
	projects.POST("", controller.CreateProject)
	projects.PATCH("/:project", controller.UpdateProject)
	projects.DELETE("/:project", controller.DeleteProject)

	tasks := v1.Group("/tasks", middleware.RequireClientOrSuper())
	tasks.GET("", controller.ListTasks)
	tasks.GET("/:task", controller.GetTask)
	sessions := v1.Group("/sessions/:session", middleware.RequireClientOrSuper())
	sessions.GET("/inputs", controller.ListSessionInputs)
	sessions.DELETE("/inputs/:input", controller.CancelSessionInput)
	sessions.POST("/inputs/:input/steer", controller.SteerSessionInput)
	workflows := v1.Group("/workflows", middleware.RequireClientOrSuper())
	workflows.GET("", controller.ListWorkflows)
	workflows.POST("/saved", controller.SaveWorkflow)
	workflows.GET("/:workflow", controller.GetWorkflow)
	workflows.POST("/:workflow/start", middleware.RequireKind(auth.KindClient), controller.ApproveWorkflow)

	v1.GET("/objects/:type/:id", controller.Recall)

	return r
}
