package controller

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/internal/service"
	"github.com/yockii/giserver-express/pkg/server"
	"github.com/yockii/giserver-express/pkg/util"
)

var DataController = new(dataController)

type dataController struct{}

func (*dataController) Add(ctx *fiber.Ctx) error {
	data := new(model.Data)
	if err := ctx.BodyParser(data); err != nil {
		logger.Errorln(err)
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	if data.SpaceId == 0 {
		return ctx.JSON(&server.CommonResponse{
			Code: -1,
			Msg:  "spaceId must be provided",
		})
	}
	d, err := service.DataService.Add(data)
	if err != nil {
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	if d {
		return ctx.JSON(&server.CommonResponse{
			Code: -1,
			Msg:  "spaceId & name duplicated",
		})
	} else {
		return ctx.JSON(&server.CommonResponse{
			Data: data.Id,
		})
	}
}

func (*dataController) Update(ctx *fiber.Ctx) error {
	data := new(model.Data)
	if err := ctx.BodyParser(data); err != nil {
		logger.Errorln(err)
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	if data.Id == 0 {
		return ctx.JSON(&server.CommonResponse{
			Code: -1,
			Msg:  "id must be provided",
		})
	}
	err := service.DataService.Update(data)
	if err != nil {
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	return ctx.JSON(&server.CommonResponse{})
}

func (*dataController) List(ctx *fiber.Ctx) error {
	condition := new(model.Data)
	if err := ctx.QueryParser(condition); err != nil {
		logger.Errorln(err)
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	limit, offset, orderBy, err := server.ParsePaginationInfoFromQuery(ctx, condition)
	if err != nil {
		return ctx.Status(fiber.StatusBadRequest).JSON(&server.CommonResponse{
			Code: -1,
			Msg:  err.Error(),
		})
	}
	total, list, err := service.DataService.List(condition, offset, limit, orderBy)
	if err != nil {
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	return ctx.JSON(&server.CommonResponse{
		Data: &server.Paginate{
			Total:  total,
			Offset: offset,
			Limit:  limit,
			Items:  list,
		},
	})
}

func (c *dataController) DataFile(ctx *fiber.Ctx) error {
	spaceName := util.UnescapeURLPath(ctx.Params("spaceName"))
	dataName := util.UnescapeURLPath(ctx.Params("dataName"))

	dotIdx := strings.LastIndex(dataName, ".")
	if dotIdx < 0 {
		return ctx.SendStatus(fiber.StatusNotFound)
	}
	suffix := strings.ToUpper(dataName[dotIdx:])
	// dataType 约定为不带点（如 KML）
	ext := strings.TrimPrefix(suffix, ".")
	var data *model.Data
	data = service.DataService.GetFromCache(spaceName, ext, dataName)
	if data == nil {
		space, err := service.SpaceService.FindByName(spaceName)
		if err != nil {
			return ctx.SendStatus(fiber.StatusInternalServerError)
		}
		if space == nil {
			return ctx.SendStatus(fiber.StatusNotFound)
		}
		data, err = service.DataService.GetBySpaceIdAndDataName(space.Id, ext, dataName)
		if err == nil && data == nil {
			// 兼容历史数据中 dataType 带点的写法（如 .KML）
			data, err = service.DataService.GetBySpaceIdAndDataName(space.Id, suffix, dataName)
		}
		if err != nil {
			return ctx.SendStatus(fiber.StatusInternalServerError)
		}
		if data == nil {
			return ctx.SendStatus(fiber.StatusNotFound)
		}
		service.DataService.Cache(spaceName, data.DataType, data)
	}

	if data.DataStoreTypeId == -1 {
		return c.sendFromLocalFile(ctx, data, data.DataName)
	}
	store, err := service.StoreService.GetById(data.DataStoreTypeId)
	if err != nil {
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	if store == nil {
		return ctx.SendStatus(fiber.StatusNotFound)
	}
	if store.StoreType == -1 {
		return c.sendFromLocalFile(ctx, data, data.DataName)
	}
	objectKey := store.Path + data.DataConfigPath + "/" + data.DataName
	fileInfo := util.HashHex(objectKey)
	if ctx.Get(fiber.HeaderIfNoneMatch) == fileInfo {
		return ctx.SendStatus(fiber.StatusNotModified)
	}
	reader, err := service.OssService.StreamFromStore(store, objectKey)
	if err != nil {
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	ctx.Set(fiber.HeaderETag, fileInfo)
	return ctx.SendStream(reader)
}

func (c *dataController) sendFromLocalFile(ctx *fiber.Ctx, data *model.Data, elems ...string) error {
	fp, ok := util.SafeJoin(data.DataConfigPath, elems...)
	if !ok {
		logger.Warnf("path traversal blocked: dataId=%d %v", data.Id, elems)
		return ctx.SendStatus(fiber.StatusNotFound)
	}
	f, err := os.Open(fp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ctx.SendStatus(fiber.StatusNotFound)
		}
		logger.Errorln(err)
		return ctx.SendStatus(fiber.StatusInternalServerError)
	}
	if fs, _ := f.Stat(); fs != nil {
		if fs.IsDir() {
			f.Close()
			return ctx.SendStatus(fiber.StatusNotFound)
		}
		fileInfo := strconv.FormatInt(fs.ModTime().Unix(), 16)
		if ctx.Get(fiber.HeaderIfNoneMatch) == fileInfo {
			f.Close()
			return ctx.SendStatus(fiber.StatusNotModified)
		}
		ctx.Set(fiber.HeaderETag, fileInfo)
	}
	return ctx.SendStream(f)
}
