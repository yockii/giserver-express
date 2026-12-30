package service

import (
	"errors"
	"io"
	"os"
	"sync"

	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/pkg/database"
	"github.com/yockii/giserver-express/pkg/util"
)

var MapTileService = &mapTileService{
	mtInfoMap: make(map[string]*model.MapTile),
}

type mapTileService struct {
	mtInfoMap map[string]*model.MapTile
	lock      sync.RWMutex
}

func (s *mapTileService) Add(vt *model.MapTile) (duplicated bool, err error) {
	var c int64
	c, err = database.DB.Count(&model.MapTile{
		Name: vt.Name,
	})
	if err != nil {
		logger.Errorln(err)
		return
	}
	if c > 0 {
		duplicated = true
		return
	}

	vt.Id = database.Int64(util.SnowflakeId())

	sess := database.DB.NewSession()
	sess.Begin()
	defer sess.Close()
	_, err = sess.Insert(vt)
	if err != nil {
		logger.Errorln(err)
		return
	}
	err = sess.Commit()
	if err != nil {
		logger.Errorln(err)
		return
	}
	return
}

func (s *mapTileService) Update(vectorTile *model.MapTile) error {
	if vectorTile.Id == 0 {
		return errors.New("ID must be provided")
	}
	old, err := s.GetById(vectorTile.Id)
	if err != nil {
		return err
	}

	sess := database.DB.NewSession()
	sess.Begin()
	defer sess.Close()

	if _, err := sess.ID(vectorTile.Id).Update(vectorTile); err != nil {
		logger.Errorln(err)
		return err
	}

	if err := sess.Commit(); err != nil {
		logger.Errorln(err)
		return err
	}
	// 配置已变更，清除旧缓存（含改名的情况）
	if old != nil {
		s.ClearCache(old.Name)
	}
	return nil
}

func (s *mapTileService) Delete(id database.Int64) (err error) {
	old, err := s.GetById(id)
	if err != nil {
		return err
	}

	sess := database.DB.NewSession()
	sess.Begin()
	defer sess.Close()

	_, err = sess.Delete(&model.MapTile{Id: id})
	if err != nil {
		logger.Errorln(err)
		return
	}
	err = sess.Commit()
	if err != nil {
		logger.Errorln(err)
		return
	}
	if old != nil {
		s.ClearCache(old.Name)
	}
	return
}

func (*mapTileService) List(condition *model.MapTile, offset, limit int, orderBy string) (total int64, list []*model.MapTile, err error) {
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

// GetById 直接从数据库加载，不经缓存
func (*mapTileService) GetById(id database.Int64) (*model.MapTile, error) {
	mt := &model.MapTile{Id: id}
	exists, err := database.DB.Get(mt)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	return mt, nil
}

func (s *mapTileService) FindByName(name string) (*model.MapTile, error) {
	if name == "" {
		return nil, nil
	}
	s.lock.RLock()
	vt, ok := s.mtInfoMap[name]
	s.lock.RUnlock()
	if ok && vt != nil {
		return vt, nil
	}

	s.lock.Lock()
	defer s.lock.Unlock()
	// 双重检查，避免并发请求时重复查询
	if vt, ok = s.mtInfoMap[name]; ok && vt != nil {
		return vt, nil
	}

	vt = new(model.MapTile)
	vt.Name = name
	exist, err := database.DB.Get(vt)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if !exist {
		return nil, nil
	}

	s.mtInfoMap[name] = vt

	return vt, nil
}

func (s *mapTileService) ClearCache(names ...string) {
	s.lock.Lock()
	defer s.lock.Unlock()

	for _, name := range names {
		delete(s.mtInfoMap, name)
	}
}

func (s *mapTileService) ReadFile(name string, dirAndFile ...string) (io.Reader, error) {
	vt, err := s.FindByName(name)
	if err != nil {
		return nil, err
	}
	if vt == nil {
		return nil, nil
	}
	store, err := StoreService.GetById(vt.StoreId)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if store == nil {
		return nil, nil
	}
	if store.StoreType == -1 {
		// 本地存储
		fp, ok := util.SafeJoin(store.Path, append([]string{vt.PathName}, dirAndFile...)...)
		if !ok {
			logger.Warnf("path traversal blocked: store=%s pathName=%s %v", store.Name, vt.PathName, dirAndFile)
			return nil, nil
		}
		file, err := os.Open(fp)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil
			}
			logger.Errorln(err)
			return nil, err
		}
		return file, nil
	} else if store.StoreType == 1 {
		objectKey := store.Path + vt.PathName
		for _, p := range dirAndFile {
			if len(p) > 0 {
				objectKey += "/" + p
			}
		}
		return OssService.StreamFromStore(store, objectKey)
	}
	return nil, nil
}
