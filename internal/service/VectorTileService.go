package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/beevik/etree"
	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/internal/domain"
	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/pkg/database"
	"github.com/yockii/giserver-express/pkg/util"
)

var VectorTileService = &vectorTileService{
	indexCache: make(map[string]string),
	vtInfoMap:  make(map[string]*model.VectorTile),
}

type vectorTileService struct {
	indexCache map[string]string
	vtInfoMap  map[string]*model.VectorTile
	lock       sync.RWMutex
}

func (s *vectorTileService) Add(vt *model.VectorTile) (duplicated bool, err error) {
	var c int64
	c, err = database.DB.Count(&model.VectorTile{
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

func (s *vectorTileService) Update(vectorTile *model.VectorTile) error {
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

func (s *vectorTileService) Delete(id database.Int64) (err error) {
	old, err := s.GetById(id)
	if err != nil {
		return err
	}

	sess := database.DB.NewSession()
	sess.Begin()
	defer sess.Close()

	_, err = sess.Delete(&model.VectorTile{Id: id})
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

func (*vectorTileService) List(condition *model.VectorTile, offset, limit int, orderBy string) (total int64, list []*model.VectorTile, err error) {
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
func (*vectorTileService) GetById(id database.Int64) (*model.VectorTile, error) {
	vt := &model.VectorTile{Id: id}
	exists, err := database.DB.Get(vt)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	return vt, nil
}

func (s *vectorTileService) FindByName(name string) (*model.VectorTile, error) {
	if name == "" {
		return nil, nil
	}
	s.lock.RLock()
	vt, ok := s.vtInfoMap[name]
	s.lock.RUnlock()
	if ok && vt != nil {
		return vt, nil
	}

	s.lock.Lock()
	defer s.lock.Unlock()
	// 双重检查，避免并发请求时重复查询
	if vt, ok = s.vtInfoMap[name]; ok && vt != nil {
		return vt, nil
	}

	vt = new(model.VectorTile)
	vt.Name = name
	exist, err := database.DB.Get(vt)
	if err != nil {
		logger.Errorln(err)
		return nil, err
	}
	if !exist {
		return nil, nil
	}

	s.vtInfoMap[name] = vt

	return vt, nil
}

// child 查找子元素，父元素为空时返回空而不 panic
func child(parent *etree.Element, path string) *etree.Element {
	if parent == nil {
		return nil
	}
	return parent.SelectElement(path)
}

// nodeText 返回元素文本，元素为空时返回空串
func nodeText(el *etree.Element) string {
	if el == nil {
		return ""
	}
	return el.Text()
}

// elemFloat 读取子元素文本并转为数字，元素不存在时返回错误
func elemFloat(parent *etree.Element, path string) (float64, error) {
	el := child(parent, path)
	if el == nil {
		return 0, fmt.Errorf("cache config node missing: %s", path)
	}
	return strconv.ParseFloat(el.Text(), 64)
}

func (s *vectorTileService) GetIndex(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	s.lock.RLock()
	ij, ok := s.indexCache[name]
	s.lock.RUnlock()
	if ok && ij != "" {
		return ij, nil
	}

	vectorTile, err := s.FindByName(name)
	if err != nil {
		return "", err
	}
	if vectorTile == nil {
		return "", nil
	}

	// 存在则获取对应的文件
	store, err := StoreService.GetById(vectorTile.StoreId)
	if err != nil {
		logger.Errorln(err)
		return "", err
	}
	if store == nil {
		return "", nil
	}
	xmlDoc := etree.NewDocument()
	if store.StoreType == -1 {
		// 本地存储
		err = xmlDoc.ReadFromFile(filepath.Join(store.Path, vectorTile.PathName, vectorTile.IndexFileName))
		if err != nil {
			logger.Errorln(err)
			return "", err
		}
	} else if store.StoreType == 1 {
		objectKey := store.Path + vectorTile.PathName + "/" + vectorTile.IndexFileName
		var reader io.Reader
		reader, err = OssService.StreamFromStore(store, objectKey)
		if err != nil {
			return "", err
		}
		if _, err = xmlDoc.ReadFrom(reader); err != nil {
			return "", err
		}
	} else {
		return "", nil
	}
	// xml读取完毕，开始构造json
	root := xmlDoc.SelectElement("SuperMapCache")
	if root == nil {
		return "", errors.New("cache config node missing: SuperMapCache")
	}

	scaleValueElements := root.FindElements("//sml:Scales/sml:Scale/sml:Value")
	var scales []float64
	for _, v := range scaleValueElements {
		f, e := strconv.ParseFloat(v.Text(), 64)
		if e != nil {
			logger.Errorln(e)
			return "", e
		}
		scales = append(scales, f)
	}

	smlBounds := child(root, "sml:Bounds")
	bound := domain.SuperMapMvtBound{}
	{
		if bound.Left, err = elemFloat(smlBounds, "sml:Left"); err != nil {
			return "", err
		}
		if bound.Top, err = elemFloat(smlBounds, "sml:Top"); err != nil {
			return "", err
		}
		if bound.Right, err = elemFloat(smlBounds, "sml:Right"); err != nil {
			return "", err
		}
		if bound.Bottom, err = elemFloat(smlBounds, "sml:Bottom"); err != nil {
			return "", err
		}
		bound.LeftBottom = domain.Point{
			X: bound.Left,
			Y: bound.Bottom,
		}
		bound.RightTop = domain.Point{
			X: bound.Right,
			Y: bound.Top,
		}
	}

	var imageSize float64 = 512
	if imageSize, err = elemFloat(root, "sml:ImageSize"); err != nil {
		return "", err
	}

	idx := &domain.SuperMapMvtIndex{
		ViewBounds: bound,
		Viewer: domain.SuperMapMvtViewer{
			Top:     0,
			Left:    0,
			Bottom:  imageSize,
			Right:   imageSize,
			Width:   imageSize,
			Height:  imageSize,
			LeftTop: domain.Point{},
			RightBottom: domain.Point{
				X: imageSize,
				Y: imageSize,
			},
		},
		CoordUnit: "DEGREE",
		Scale:     0,
		TrackingLayer: domain.SuperMapMvtTrackingLayer{
			HighlightTargets: make([]string, 0),
		},
		VisibleScales:        scales,
		Dpi:                  96,
		VisibleScalesEnabled: true,
		Center: domain.Point{
			X: (bound.Left + bound.Right) / 2,
			Y: (bound.Top + bound.Bottom) / 2,
		},
		RectifyType:            "BYCENTERANDMAPSCALE",
		UserToken:              domain.SuperMapMvtUserToken{},
		AutoAvoidEffectEnabled: true,
		Name:                   vectorTile.Name,
		Bounds:                 bound,
		ReturnType:             "URL",
	}
	{
		if idx.Scale, err = elemFloat(root, "sml:ScaleOriginalResolution"); err != nil {
			return "", err
		}

		idx.Layers = append(idx.Layers, domain.SuperMapMvtLayer{
			Visible: true,
			Name:    vectorTile.Name,
			Bounds:  bound,
			Type:    "CUSTOM",
		})

		crs := child(root, "sml:CoordinateReferenceSystem")
		gcs := child(crs, "sml:GeographicCoordinateSystem")
		datum := child(gcs, "sml:HorizonalGeodeticDatum")
		ellipsoid := child(datum, "sml:Ellipsoid")
		primeMeridian := child(gcs, "sml:PrimeMeridian")

		var semiMajorAxis float64
		semiMajorAxis, err = elemFloat(ellipsoid, "sml:SemiMajorAxis")
		if err != nil {
			logger.Errorln(err)
			return "", err
		}

		crsName := nodeText(child(child(crs, "sml:Nameset"), "sml:name"))
		coordUnit := nodeText(child(gcs, "sml:Units"))
		primeMeridianName := nodeText(child(child(primeMeridian, "sml:Nameset"), "sml:Name"))

		idx.PrjCoordSys = domain.SuperMapMvtPrjCoorSys{
			DistanceUnit:    nodeText(child(crs, "sml:Units")),
			ProjectionParam: domain.SuperMapMvtProjParam{},
			EpsgCode:        nodeText(child(crs, "sml:EPSGCode")),
			CoordUnit:       coordUnit,
			Name:            crsName,
			Projection: domain.SuperMapMvtProjection{
				Type: "PRJ_NONPROJECTION",
			},
			Type: "PCS_EARTH_LONGITUDE_LATITUDE",
			CoordSystem: domain.SuperMapMvtCoordSystem{
				Datum: domain.SuperMapMvtCoordSystemDatum{
					Name: nodeText(child(child(datum, "sml:Nameset"), "sml:Name")),
					Type: "DATUM_CHINA_2000",
					Spheroid: domain.SuperMapMvtCoordSystemDatumSpheroid{
						Flatten: 0.003352810681182319,
						Name:    nodeText(child(child(ellipsoid, "sml:Nameset"), "sml:Name")),
						Axis:    semiMajorAxis,
						Type:    "SPHEROID_CHINA_2000",
					},
				},
				Unit:           coordUnit,
				SpatialRefType: "SPATIALREF_EARTH_PROJECTION",
				Name:           crsName,
				Type:           strings.ToUpper(crsName),
				PrimeMeridian: domain.SuperMapMvtCoordSystemPrimeMeridian{
					LongitudeValue: 0,
					Name:           primeMeridianName,
					Type:           "PRIMEMERIDIAN_" + strings.ToUpper(primeMeridianName),
				},
			},
		}
	}
	var result []byte
	result, err = json.Marshal(idx)
	if err != nil {
		logger.Errorln(err)
		return "", err
	}

	indexStr := string(result)
	s.lock.Lock()
	defer s.lock.Unlock()
	s.indexCache[name] = indexStr
	return indexStr, nil
}

func (s *vectorTileService) ClearCache(names ...string) {
	s.lock.Lock()
	defer s.lock.Unlock()

	for _, name := range names {
		delete(s.vtInfoMap, name)
		delete(s.indexCache, name)
	}
}

func (s *vectorTileService) ReadMvtFile(name string, dirAndFile ...string) (io.Reader, error) {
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
