package middleware

import (
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
)

const claimsKey = "solax.claims"

func Authenticate() gin.HandlerFunc {
	return func(c *gin.Context) {
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok || token == "" {
			Abort(c, errs.ErrUnauthorized)
			return
		}
		cl, err := auth.Verify(c.Request.Context(), token)
		if err != nil {
			Abort(c, err)
			return
		}
		if cl.Kind == auth.KindMachine {
			Abort(c, errs.ErrForbidden)
			return
		}
		c.Set(claimsKey, cl)
		c.Next()
	}
}

func RequireKind(kinds ...auth.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !slices.Contains(kinds, Claims(c).Kind) {
			Abort(c, errs.ErrForbidden)
			return
		}
		c.Next()
	}
}

func RequireSuper() gin.HandlerFunc {
	return func(c *gin.Context) {
		if cl := Claims(c); cl.Kind != auth.KindAgent || !cl.Super {
			Abort(c, errs.ErrForbidden)
			return
		}
		c.Next()
	}
}

func RequireClientOrSuper() gin.HandlerFunc {
	return func(c *gin.Context) {
		cl := Claims(c)
		if cl.Kind != auth.KindClient && !(cl.Kind == auth.KindAgent && cl.Super) {
			Abort(c, errs.ErrForbidden)
			return
		}
		c.Next()
	}
}

func Claims(c *gin.Context) auth.Claims {
	v, _ := c.Get(claimsKey)
	cl, _ := v.(auth.Claims)
	return cl
}

func Actor(c *gin.Context) model.Actor { return Claims(c).Actor() }
