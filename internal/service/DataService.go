package service

import (
	"errors"
	"strings"
	"sync"

	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/pkg/database"
	"github.com/yockii/giserver-express/pkg/util"
)

var DataService = &dataService{
	scpCache: make(map[string]map[string]map[string]*model.Data),
}

type dataService struct {
	scpCache map[string]map[string]map[string]*model.Data
	lock     sync.RWMutex
}

func (*dataService) Add(data *model.Data) (duplicated bool, err error) {
	var c int64
	c, err = database.DB.Count(&model.Data{
		SpaceId: data.SpaceId,
		Name:    data.Name,
	})
	if err != nil {
		logger.Errorln(err)
		return
	}
	if c > 0 {
		duplicated = true
		return
	}
	data.Id = database.Int64(util.SnowflakeId())

	var omitCols []string
	if data.Name == "" {
		omitCols = append(omitCols, "name")
	}
	if data.DataType == "" {
		omitCols = append(omitCols, "data_type")
	}

	_, err = database.DB.Omit(omitCols...).Insert(data)
	if err != nil {
		logger.Errorln(err)
	}
	return
}

func (s *dataService) Update(data *model.Data) error {
	if data.Id == 0 {
		return errors.New("ID must be provided")
	}

	_, err := database.DB.ID(data.Id).Update(data)
	if err != nil {
		logger.Errorln(err)
		return err
	}
	s.removeFromCache(data.Id)
	return nil
}

// removeFromCache 清除指定数据的缓存（配置更新后调用）
func (s *dataService) removeFromCache(id database.Int64) {
	s.lock.Lock()
	defer s.lock.Unlock()
	for spaceName, dtMap := range s.scpCache {
		for dataType, dataMap := range dtMap {
			for name, d := range dataMap {
				if d.Id == id {
					delete(dataMap, name)
				}
			}
			if len(dataMap) == 0 {
				delete(dtMap, dataType)
			}
		}
		if len(dtMap) == 0 {
			delete(s.scpCache, spaceName)
		}
	}
}

func (*dataService) Delete(id database.Int64) (err error) {
	sess := database.DB.NewSession()
	sess.Begin()
	defer sess.Close()

	_, err = sess.Delete(&model.Data{Id: id})
	if err != nil {
		logger.Errorln(err)
		return
	}
	err = sess.Commit()
	if err != nil {
		logger.Errorln(err)
	}
	return
}

func (*dataService) List(condition *model.Data, offset, limit int, orderBy string) (total int64, list []*model.Data, err error) {
	if offset < 0 {
		offset = 0
	}
	if limit > 0 {
		if limit > 1000 {
			limit = 1000
		}
	} else {
		limit = 1000
	}
	sess := database.DB.Limit(limit, offset)
	if condition.Name != "" {
		sess.Where("name like ?", "%"+condition.Name+"%")
		condition.Name = ""
	}
	if orderBy != "" {
		sess.OrderBy(orderBy)
	}
	total, err = sess.FindAndCount(&list, condition)
	if err != nil {
		logger.Errorln(err)
	}
	return
}

func (*dataService) FindByName(name string) (*model.Data, error) {
	data := new(model.Data)
	data.Name = name
	exist, err := database.DB.Get(data)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if exist {
		return data, nil
	}
	return nil, nil
}

func (*dataService) FindSpaceDataList(spaceId database.Int64) (datas []*model.Data, err error) {
	err = database.DB.Find(&datas, &model.Data{SpaceId: spaceId})
	if err != nil {
		logger.Errorln(err)
	}
	return
}

func (s *dataService) GetBySpaceIdAndDataName(spaceId database.Int64, dataType string, name string) (*model.Data, error) {
	data := &model.Data{
		SpaceId: spaceId,
		Name:    name,
	}
	session := database.DB.NewSession()
	if dataType != "" {
		data.DataType = strings.ToUpper(dataType)
	} else {
		session.Where("data_type=? or data_type=?", "OSGB", "S3M")
	}
	exists, err := session.Get(data)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if exists {
		return data, nil
	}
	return nil, nil
}

func (s *dataService) GetById(id database.Int64) (*model.Data, error) {
	data := &model.Data{Id: id}

	exists, err := database.DB.Get(data)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if exists {
		return data, nil
	}
	return nil, nil
}

func (s *dataService) GetFromCache(spaceName string, dataType string, dataName string) *model.Data {
	dataType = strings.ToUpper(dataType)
	s.lock.RLock()
	defer s.lock.RUnlock()
	spaceDataMap, hasSpace := s.scpCache[spaceName]
	if !hasSpace {
		return nil
	}
	// 层级为 空间名 -> 数据类型 -> 数据名
	dt, hasDataType := spaceDataMap[dataType]
	if !hasDataType {
		return nil
	}
	data, hasData := dt[dataName]
	if !hasData {
		return nil
	}
	return data
}

func (s *dataService) Cache(spaceName string, dataType string, data *model.Data) {
	s.lock.Lock()
	defer s.lock.Unlock()

	spaceDataMap, hasSpace := s.scpCache[spaceName]
	if !hasSpace || spaceDataMap == nil {
		spaceDataMap = make(map[string]map[string]*model.Data)
		s.scpCache[spaceName] = spaceDataMap
	}
	dtMap, hasDt := spaceDataMap[dataType]
	if !hasDt || dtMap == nil {
		dtMap = make(map[string]*model.Data)
		spaceDataMap[dataType] = dtMap
	}
	dtMap[data.Name] = data
}
