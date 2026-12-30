package controller

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/internal/service"
	"github.com/yockii/giserver-express/pkg/config"
	"github.com/yockii/giserver-express/pkg/database"
	"github.com/yockii/giserver-express/pkg/server"
	"github.com/yockii/giserver-express/pkg/util"
)

var DebugController = new(debugController)

type debugController struct{}

const ossDebugPrefix = "[oss-debug] "

// OssFile 读取指定 OSS 存储中的对象并返回，用于测试 OSS 连通性
// GET /debug/oss/:store/*    store 为存储配置的 id 或名称，* 为对象在 OSS 中的完整 Key
// 无论成败都会在日志中打印详细的连接信息（存储配置、请求地址、DNS/TCP/TLS 探测、OSS 响应）
func (c *debugController) OssFile(ctx *fiber.Ctx) error {
	// 双重保护：即使被意外注册，非调试模式下也不可用
	if !config.IsDebug() {
		return ctx.SendStatus(fiber.StatusNotFound)
	}

	objectKey := strings.Trim(util.UnescapeURLPath(ctx.Params("*")), "/")
	if objectKey == "" {
		return ctx.Status(fiber.StatusBadRequest).JSON(&server.CommonResponse{
			Code: -1,
			Msg:  "object key must be provided",
		})
	}

	store, err := c.findStore(util.UnescapeURLPath(ctx.Params("store")))
	if err != nil {
		logger.Errorln(err)
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	if store == nil {
		return ctx.Status(fiber.StatusNotFound).JSON(&server.CommonResponse{
			Code: -1,
			Msg:  "store not found: " + ctx.Params("store"),
		})
	}
	if store.StoreType != 1 {
		return ctx.Status(fiber.StatusBadRequest).JSON(&server.CommonResponse{
			Code: -1,
			Msg:  fmt.Sprintf("store [%s] is not an OSS store", store.Name),
		})
	}

	report, result, err := service.OssService.DebugRead(store, objectKey)
	c.logOssReport(report)

	if err != nil {
		// OSS 返回了状态码则原样返回，网络层错误返回 502
		status := fiber.StatusBadGateway
		if report.Error != nil && report.Error.StatusCode > 0 {
			status = report.Error.StatusCode
		}
		return ctx.Status(status).JSON(report)
	}

	contentType := result.Header.Get(fiber.HeaderContentType)
	if contentType == "" {
		contentType = fiber.MIMEOctetStream
	}
	ctx.Set(fiber.HeaderContentType, contentType)
	ctx.Set("X-Oss-Request-Id", result.Header.Get("X-Oss-Request-Id"))
	ctx.Set("X-Oss-Debug-Probe", c.probeSummary(report))
	return ctx.SendStream(result.Body)
}

// findStore 按 id（纯数字）或名称查找存储配置
func (*debugController) findStore(ident string) (*model.Store, error) {
	if id, err := strconv.ParseInt(ident, 10, 64); err == nil {
		return service.StoreService.GetById(database.Int64(id))
	}
	return service.StoreService.FindByName(ident)
}

func (*debugController) logOssReport(r *service.OssDebugReport) {
	logger.Infoln(ossDebugPrefix + "================ OSS 连通性诊断 ================")
	logger.Infof("%s存储配置: id=%d name=%s endpoint=%s bucket=%s useCname=%v",
		ossDebugPrefix, r.StoreId, r.StoreName, r.Endpoint, r.BucketName, r.UseCname)
	logger.Infof("%s  accessKeyId=%s accessKeySecret=(已隐藏, 长度 %d)", ossDebugPrefix, r.AccessKeyId, r.SecretLength)
	logger.Infof("%s  storePath=%s objectKey=%s", ossDebugPrefix, r.StorePath, r.ObjectKey)
	logger.Infof("%s请求地址: %s", ossDebugPrefix, r.URL)
	for _, w := range r.Warnings {
		logger.Infof("%s警告: %s", ossDebugPrefix, w)
	}
	for i, p := range r.Probes {
		status := "成功"
		if !p.OK {
			status = "失败"
		}
		logger.Infof("%s探测 [%d/%d] %s %s: %s (%s)",
			ossDebugPrefix, i+1, len(r.Probes), p.Step, status, p.Detail, millis(p.Elapsed))
	}

	if r.Error != nil {
		logger.Infof("%sOSS 请求 失败: %s", ossDebugPrefix, r.Error.Raw)
		if r.Error.Code != "" {
			logger.Infof("%s  StatusCode=%d Code=%s Message=%s", ossDebugPrefix, r.Error.StatusCode, r.Error.Code, r.Error.Message)
			logger.Infof("%s  requestId=%s hostId=%s", ossDebugPrefix, r.Error.RequestID, r.Error.HostID)
		}
		logger.Infof("%s排查建议: %s", ossDebugPrefix, r.Error.Hint)
		logger.Infoln(ossDebugPrefix + "结果: 失败")
		return
	}

	logger.Infof("%sOSS 请求 成功: HTTP %d (%dms)", ossDebugPrefix, r.StatusCode, r.ElapsedMs)
	logger.Infof("%s  %s", ossDebugPrefix, formatHeaders(r.Headers))
	logger.Infoln(ossDebugPrefix + "结果: 成功")
}

// probeSummary 汇总各步耗时，便于在响应头中快速查看
func (*debugController) probeSummary(r *service.OssDebugReport) string {
	parts := make([]string, 0, len(r.Probes)+1)
	for _, p := range r.Probes {
		parts = append(parts, strings.ToLower(p.Step)+"="+millis(p.Elapsed))
	}
	parts = append(parts, fmt.Sprintf("oss=%dms", r.ElapsedMs))
	return strings.Join(parts, ", ")
}

func millis(d time.Duration) string {
	return fmt.Sprintf("%dms", d.Milliseconds())
}

func formatHeaders(h map[string]string) string {
	keys := make([]string, 0, len(h))
	for k := range h {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+h[k])
	}
	return strings.Join(parts, "  ")
}
