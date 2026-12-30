package server

import (
	"net"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/pkg/config"
	"github.com/yockii/giserver-express/pkg/database"
)

type webApp struct {
	app *fiber.App
}

var defaultApp *webApp

func init() {
	initServerDefault()

	initFiberParser()

	defaultApp = InitWebApp(nil)
}

func initServerDefault() {
	config.DefaultInstance.SetDefault("server.port", 13579)
	config.DefaultInstance.SetDefault("server.readTimeout", "30s")
	config.DefaultInstance.SetDefault("server.idleTimeout", "120s")
	// 允许跨域的来源，逗号分隔，* 表示全部
	config.DefaultInstance.SetDefault("server.allowOrigins", "*")
	// 管理接口鉴权密钥，为空则不鉴权
	config.DefaultInstance.SetDefault("manage.apiKey", "")
}

func initFiberParser() {
	customDateTime := fiber.ParserType{
		Customtype: database.DateTime{},
		Converter:  database.DateTimeConverter,
	}
	fiber.SetParserDecoder(fiber.ParserConfig{
		IgnoreUnknownKeys: true,
		ParserType:        []fiber.ParserType{customDateTime},
		ZeroEmpty:         true,
	})
}

func InitWebApp(views fiber.Views) *webApp {
	initFiberParser()
	app := fiber.New(fiber.Config{
		DisableStartupMessage: true,
		Views:                 views,
		ReadTimeout:           config.GetDuration("server.readTimeout"),
		IdleTimeout:           config.GetDuration("server.idleTimeout"),
		ErrorHandler: func(ctx *fiber.Ctx, err error) error {
			// 统一记录请求处理错误：404 仅 debug 级别，5xx 记录原因
			code := fiber.StatusInternalServerError
			if fiberErr, ok := err.(*fiber.Error); ok {
				code = fiberErr.Code
			}
			if code == fiber.StatusNotFound {
				logger.Debugf("no route matched: method=%s path=%s", ctx.Method(), ctx.Path())
			} else if code >= fiber.StatusInternalServerError {
				logger.Errorf("request failed: method=%s path=%s error=%v", ctx.Method(), ctx.Path(), err)
			}
			return fiber.DefaultErrorHandler(ctx, err)
		},
	})
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
		StackTraceHandler: func(ctx *fiber.Ctx, e interface{}) {
			logger.Error(e)
		},
	}))
	app.Use(cors.New(cors.Config{
		AllowOrigins: config.GetString("server.allowOrigins"),
	}))
	app.Use(RequestLogger)

	return &webApp{app}
}

func (a *webApp) Listener(ln net.Listener) error {
	return a.app.Listener(ln)
}
func (a *webApp) Static(dir string) {
	a.app.Static("/", dir, fiber.Static{
		Compress: true,
	})
}

func (a *webApp) Use(args ...interface{}) fiber.Router {
	return a.app.Use(args...)
}
func (a *webApp) Group(path string, handlers ...fiber.Handler) fiber.Router {
	return a.app.Group(path, handlers...)
}
func (a *webApp) All(path string, handlers ...fiber.Handler) fiber.Router {
	return a.app.All(path, handlers...)
}
func (a *webApp) Get(path string, handlers ...fiber.Handler) fiber.Router {
	return a.app.Get(path, handlers...)
}
func (a *webApp) Put(path string, handlers ...fiber.Handler) fiber.Router {
	return a.app.Put(path, handlers...)
}
func (a *webApp) Post(path string, handlers ...fiber.Handler) fiber.Router {
	return a.app.Post(path, handlers...)
}
func (a *webApp) Delete(path string, handlers ...fiber.Handler) fiber.Router {
	return a.app.Delete(path, handlers...)
}
func (a *webApp) Start(addr string) error {
	for _, route := range a.app.GetRoutes(true) {
		logger.Debugf("registered route: %s %s", route.Method, route.Path)
	}
	return a.app.Listen(addr)
}
func (a *webApp) Shutdown() error {
	return a.app.Shutdown()
}

func Listener(ln net.Listener) error {
	return defaultApp.Listener(ln)
}
func Static(dir string) {
	defaultApp.Static(dir)
}

func Use(args ...interface{}) fiber.Router {
	return defaultApp.Use(args...)
}
func Group(path string, handlers ...fiber.Handler) fiber.Router {
	return defaultApp.Group(path, handlers...)
}
func All(path string, handlers ...fiber.Handler) fiber.Router {
	return defaultApp.All(path, handlers...)
}
func Get(path string, handlers ...fiber.Handler) fiber.Router {
	return defaultApp.Get(path, handlers...)
}
func Put(path string, handlers ...fiber.Handler) fiber.Router {
	return defaultApp.Put(path, handlers...)
}
func Post(path string, handlers ...fiber.Handler) fiber.Router {
	return defaultApp.Post(path, handlers...)
}
func Delete(path string, handlers ...fiber.Handler) fiber.Router {
	return defaultApp.Delete(path, handlers...)
}
func Start() error {
	if config.GetString("manage.apiKey") == "" {
		logger.Warn("未配置 manage.apiKey，管理接口未鉴权！生产环境请在配置文件中设置")
	}
	return defaultApp.Start(":" + config.GetString("server.port"))
}
func Shutdown() error {
	return defaultApp.Shutdown()
}

// ShutdownWithTimeout 在限定时间内等待处理中的请求完成
func ShutdownWithTimeout(timeout time.Duration) error {
	return defaultApp.app.ShutdownWithTimeout(timeout)
}
