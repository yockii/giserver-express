package server

import (
	"crypto/subtle"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/pkg/config"
)

// ManageAuth 管理接口鉴权：配置了 manage.apiKey 时，请求须携带 X-Api-Key（或 Authorization: Bearer <key>）且与配置一致
func ManageAuth(ctx *fiber.Ctx) error {
	key := config.GetString("manage.apiKey")
	if key == "" {
		return ctx.Next()
	}
	provided := ctx.Get("X-Api-Key")
	if provided == "" {
		if auth := ctx.Get(fiber.HeaderAuthorization); strings.HasPrefix(auth, "Bearer ") {
			provided = strings.TrimPrefix(auth, "Bearer ")
		}
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(key)) != 1 {
		return ctx.Status(fiber.StatusUnauthorized).JSON(&CommonResponse{
			Code: -1,
			Msg:  "invalid or missing api key",
		})
	}
	return ctx.Next()
}

// RequestLogger 请求日志（debug 级别）：方法、路径、状态码、耗时
func RequestLogger(ctx *fiber.Ctx) error {
	start := time.Now()
	err := ctx.Next()
	logger.Debugf("%s %s -> %d (%s)", ctx.Method(), ctx.Path(), ctx.Response().StatusCode(), time.Since(start).Round(time.Millisecond))
	return err
}
