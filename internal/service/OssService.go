package service

import (
	"errors"
	"io"
	"strings"
	"sync"

	logger "github.com/sirupsen/logrus"

	"github.com/yockii/giserver-express/internal/model"
	"github.com/yockii/giserver-express/pkg/aliyun"
	"github.com/yockii/giserver-express/pkg/database"
	"github.com/yockii/giserver-express/pkg/util"
)

var OssService = &ossService{ossClients: make(map[database.Int64]*aliyun.OssClient)}

type ossService struct {
	ossClients map[database.Int64]*aliyun.OssClient
	lock       sync.RWMutex
}

func (s *ossService) StreamFromStore(store *model.Store, objectKey string) (io.Reader, error) {
	client := s.getClient(store)
	if client == nil {
		return nil, errors.New("oss client not available for store " + store.Id.String())
	}
	return client.ReadStream(objectKey)
}

// getClient 获取 store 对应的 OSS 客户端，不存在时创建；创建失败返回 nil
func (s *ossService) getClient(store *model.Store) *aliyun.OssClient {
	s.lock.RLock()
	client, ok := s.ossClients[store.Id]
	s.lock.RUnlock()
	if ok {
		return client
	}

	s.lock.Lock()
	defer s.lock.Unlock()
	// 双重检查，避免并发请求时重复创建
	if client, ok = s.ossClients[store.Id]; ok {
		return client
	}
	logger.Debugf("create oss client: store=%d(%s) endpoint=%s bucket=%s cname=%v",
		store.Id, store.Name, store.Endpoint, store.BucketName, store.UseCname == 1)
	client, err := aliyun.NewOssClient(store.Endpoint, store.BucketName, store.AccessKeyId, store.AccessKeySecret, store.UseCname == 1)
	if err != nil {
		logger.Errorln(err)
		return nil
	}
	s.ossClients[store.Id] = client
	return client
}

// RemoveClient 清除 store 的 OSS 客户端缓存，store 配置更新后调用
func (s *ossService) RemoveClient(id database.Int64) {
	s.lock.Lock()
	defer s.lock.Unlock()
	delete(s.ossClients, id)
}

// OssDebugReport OSS 连通性诊断结果，仅调试接口使用
type OssDebugReport struct {
	StoreId      database.Int64     `json:"storeId"`
	StoreName    string             `json:"storeName"`
	Endpoint     string             `json:"endpoint"`
	BucketName   string             `json:"bucketName"`
	UseCname     bool               `json:"useCname"`
	AccessKeyId  string             `json:"accessKeyId"` // 已遮盖
	SecretLength int                `json:"accessKeySecretLength"`
	StorePath    string             `json:"storePath"`
	ObjectKey    string             `json:"objectKey"`
	URL          string             `json:"url"`
	Warnings     []string           `json:"warnings,omitempty"`
	Probes       []aliyun.ProbeStep `json:"probes"`
	StatusCode   int                `json:"statusCode,omitempty"`
	ElapsedMs    int64              `json:"elapsedMs,omitempty"`
	Headers      map[string]string  `json:"headers,omitempty"`
	Error        *aliyun.ErrorInfo  `json:"error,omitempty"`
}

// DebugRead 供调试接口使用：不走客户端缓存，按 store 当前配置新建连接读取对象，
// 并附带 DNS/TCP/TLS 探测及 OSS 响应的详细信息；无论成败 report 均会填充
func (s *ossService) DebugRead(store *model.Store, objectKey string) (report *OssDebugReport, result *aliyun.ReadResult, err error) {
	report = &OssDebugReport{
		StoreId:      store.Id,
		StoreName:    store.Name,
		Endpoint:     store.Endpoint,
		BucketName:   store.BucketName,
		UseCname:     store.UseCname == 1,
		AccessKeyId:  util.MaskSecret(store.AccessKeyId),
		SecretLength: len(store.AccessKeySecret),
		StorePath:    store.Path,
		ObjectKey:    objectKey,
	}
	switch {
	case store.Endpoint == "":
		report.Warnings = append(report.Warnings, "Endpoint 为空")
	case store.BucketName == "":
		report.Warnings = append(report.Warnings, "BucketName 为空")
	case store.AccessKeyId == "" || store.AccessKeySecret == "":
		report.Warnings = append(report.Warnings, "AccessKeyId 或 AccessKeySecret 为空")
	}

	client, err := aliyun.NewOssClient(store.Endpoint, store.BucketName, store.AccessKeyId, store.AccessKeySecret, store.UseCname == 1)
	if err != nil {
		report.Error = &aliyun.ErrorInfo{Raw: err.Error(), Hint: "客户端初始化失败：检查 Endpoint 格式（如 https://oss-cn-hangzhou.aliyuncs.com）"}
		return
	}
	report.URL = client.RequestURL(objectKey)
	if strings.HasPrefix(report.URL, "http://") {
		report.Warnings = append(report.Warnings, "当前使用明文 HTTP（Endpoint 显式指定了 http://），生产环境建议改用 https://")
	}
	report.Probes = aliyun.Probe(report.URL)

	result, err = client.ReadStreamDetailed(objectKey)
	if err != nil {
		report.Error = aliyun.DescribeError(err)
		result = nil
		return
	}
	report.StatusCode = result.StatusCode
	report.ElapsedMs = result.Elapsed.Milliseconds()
	report.Headers = make(map[string]string, len(result.Header))
	for k, v := range result.Header {
		report.Headers[k] = strings.Join(v, ", ")
	}
	return
}
