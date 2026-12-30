package service

import (
	"errors"
	"sync"

	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/pkg/database"

	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/pkg/util"
)

var StoreService = &storeService{
	cacheByName: make(map[string]*model.Store),
	cacheById:   make(map[database.Int64]*model.Store),
}

type storeService struct {
	cacheByName map[string]*model.Store
	cacheById   map[database.Int64]*model.Store
	lock        sync.RWMutex
}

func (s *storeService) Add(store *model.Store) (duplicated bool, err error) {
	var c int64
	c, err = database.DB.Count(&model.Store{
		Name: store.Name,
	})
	if err != nil {
		logger.Errorln(err)
		return
	}
	if c > 0 {
		duplicated = true
		return
	}
	store.Id = database.Int64(util.SnowflakeId())

	var omitCols []string
	if store.Name == "" {
		omitCols = append(omitCols, "name")
	}
	if store.StoreType == 0 {
		omitCols = append(omitCols, "store_type")
	}

	_, err = database.DB.Omit(omitCols...).Insert(store)
	if err != nil {
		logger.Errorln(err)
		return
	}
	s.cache(store)
	return
}

func (s *storeService) Update(store *model.Store) error {
	if store.Id == 0 {
		return errors.New("ID must be provided")
	}
	// 密钥为占位符表示未修改，置空后 xorm 不会更新该列
	if store.AccessKeySecret == util.SecretMask {
		store.AccessKeySecret = ""
	}

	_, err := database.DB.ID(store.Id).Update(store)
	if err != nil {
		logger.Errorln(err)
		return err
	}
	// 清除缓存，后续按需从数据库重新加载完整记录，避免把部分字段的请求体缓存成残缺数据
	s.RemoveFromCache(store.Id)
	OssService.RemoveClient(store.Id)
	return nil
}

func (*storeService) Delete(id database.Int64) (err error) {
	sess := database.DB.NewSession()
	sess.Begin()
	defer sess.Close()

	_, err = sess.Delete(&model.Store{Id: id})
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

func (*storeService) List(condition *model.Store, offset, limit int, orderBy string) (total int64, list []*model.Store, err error) {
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
		return
	}
	// 列表只返回脱敏后的密钥，明文仅在新增/更新时接收
	for _, st := range list {
		if st.AccessKeySecret != "" {
			st.AccessKeySecret = util.SecretMask
		}
	}
	return
}

func (s *storeService) FindByName(name string) (*model.Store, error) {
	store := s.getFromCacheByName(name)
	if store != nil {
		return store, nil
	}
	store = new(model.Store)
	store.Name = name
	exist, err := database.DB.Get(store)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if exist {
		s.cache(store)
		return store, nil
	}
	return nil, nil
}

func (s *storeService) GetById(id database.Int64) (*model.Store, error) {
	store := s.getFromCacheById(id)
	if store != nil {
		return store, nil
	}
	store = &model.Store{Id: id}
	exists, err := database.DB.Get(store)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if exists {
		s.cache(store)
		return store, nil
	}
	return nil, nil
}

func (s *storeService) getFromCacheByName(storeName string) *model.Store {
	s.lock.RLock()
	defer s.lock.RUnlock()
	store, ok := s.cacheByName[storeName]
	if !ok {
		return nil
	}
	return store
}
func (s *storeService) getFromCacheById(id database.Int64) *model.Store {
	s.lock.RLock()
	defer s.lock.RUnlock()
	store, ok := s.cacheById[id]
	if !ok {
		return nil
	}
	return store
}

// RemoveFromCache 清除 store 的缓存（按 id 及其所有名称）
func (s *storeService) RemoveFromCache(id database.Int64) {
	s.lock.Lock()
	defer s.lock.Unlock()
	delete(s.cacheById, id)
	for name, st := range s.cacheByName {
		if st.Id == id {
			delete(s.cacheByName, name)
		}
	}
}

func (s *storeService) cache(store *model.Store) {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.cacheByName[store.Name] = store
	s.cacheById[store.Id] = store
}
