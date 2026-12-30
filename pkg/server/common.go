package server

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"github.com/yockii/giserver-express/pkg/database"
	"github.com/yockii/giserver-express/pkg/util"
)

type CommonResponse struct {
	Code int         `json:"code"`
	Msg  string      `json:"msg,omitempty"`
	Data interface{} `json:"data,omitempty"`
}

type TimeCondition struct {
	Start database.DateTime `json:"start,omitempty" query:"start"`
	End   database.DateTime `json:"end,omitempty" query:"end"`
}

type Paginate struct {
	Total  int64       `json:"total"`
	Offset int         `json:"offset"`
	Limit  int         `json:"limit"`
	Items  interface{} `json:"items"`
}

// ParsePaginationInfoFromQuery 解析分页与排序参数；排序字段按 bean 对应表的真实列名做白名单校验，非法字段返回错误
func ParsePaginationInfoFromQuery(ctx *fiber.Ctx, bean interface{}) (limit, offset int, orderBy string, err error) {
	sizeStr := ctx.Query("limit", "10")
	offsetStr := ctx.Query("offset", "0")
	limit, err = strconv.Atoi(sizeStr)
	if err != nil {
		return
	}
	offset, err = strconv.Atoi(offsetStr)
	if err != nil {
		return
	}
	if limit < -1 || limit > 1000 {
		limit = 10
	}
	if offset < -1 {
		offset = 0
	}
	orderBy = ctx.Query("orderBy") // orderBy=xxx-desc,yyy-asc,zzz
	if orderBy != "" {
		var columns map[string]bool
		columns, err = tableColumns(bean)
		if err != nil {
			return
		}
		obs := strings.Split(orderBy, ",")
		ob := ""
		for _, s := range obs {
			kds := strings.Split(s, "-")
			col := util.SnakeString(strings.TrimSpace(kds[0]))
			// 仅允许按真实存在的列排序，防止 SQL 注入
			if !columns[col] {
				err = fmt.Errorf("invalid orderBy field: %s", kds[0])
				return
			}
			ob += ", " + col
			if len(kds) == 2 {
				d := strings.ToLower(kds[1])
				if d == "desc" {
					ob += " DESC"
				}
			}
		}
		orderBy = ob[1:]
	}
	return
}

// tableColumns 获取 bean 对应表的全部列名
func tableColumns(bean interface{}) (map[string]bool, error) {
	if database.DB == nil {
		return nil, errors.New("database not initialized")
	}
	ti, err := database.DB.TableInfo(bean)
	if err != nil {
		return nil, err
	}
	if ti == nil {
		return nil, errors.New("table info not available")
	}
	seq := ti.ColumnsSeq()
	cols := make(map[string]bool, len(seq))
	for _, c := range seq {
		cols[c] = true
	}
	return cols, nil
}
