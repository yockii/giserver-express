# Giserver-express 简版图层发布加载服务
本服务创建的目的为简化三维切片缓存的发布和加载，以更高效的方式完成以上工作。

目前主要用于Cesium（超图改）的测试

功能：
- [x] 适配超图切片缓存
- [x] 适配开源切片缓存(3dtiles)
- [x] 适配矢量瓦片

构建需要 Go 1.27+（版本见 go.mod）

## 使用
1. 创建自定义空间，如名称为 testSpace 
2. 空间下创建三维数据，需要指定发布位置，如Config
3. 空间下创建场景，如testScene
4. 场景下创建图层，需要指定使用的三维数据，如 Config
5. Cesium调用

## 特别说明
由于超图数据关系问题，三维数据的名称和图层的名称需要保持一致！(调用接口程序自动处理)

三维数据文件夹中的scp文件名称与三维数据的名称保持一致！

注意，如果使用代理，并且使用了子路径，务必将 /giservices 进行特别处理，因为超图的返回要求是服务端拼接完整的请求路径，程序会将/giservices作为根路径，即 http(s)://yourdomain/giservices/..... 

代理中务必设置 Host的header，否则程序无法获取到真实的请求地址host，如nginx中：
```
proxy_set_header Host $host_name;
proxy_set_header X-Forwarded-Proto $scheme;
```

## 调试
### OSS 连通性测试
仅在调试模式下可用：启动时加 `-debug` 参数，或配置 `app.debug = true`（生产环境请勿开启）。接口位于 `/manage` 下，配置了 `manage.apiKey` 时同样需要携带。
```
GET /manage/debug/oss/{存储配置的id或名称}/{对象在OSS中的完整Key}
```
例如 `http://localhost:8080/manage/debug/oss/1/tiles/demo/tileset.json`

- 使用该存储配置的 endpoint / bucket / AK 直接请求 OSS 并返回文件内容；成功时响应头带 `X-Oss-Request-Id`、`X-Oss-Debug-Probe`（各步耗时）
- 失败时返回 JSON（状态码与 OSS 返回一致，网络层错误为 502），包含错误码、RequestId 和排查建议
- 无论成败，日志中都会打印完整的连接信息：存储配置（密钥已遮盖）、实际请求地址、DNS / TCP / TLS 逐层探测结果、OSS 响应头

常见错误：
- `NoSuchBucket`：多为 Endpoint 所在地域与桶不一致（OSS 跨地域访问会报桶不存在），或桶名拼写错误
- 日志警告“使用明文 HTTP”：Endpoint 显式写成了 `http://`，生产环境建议使用 `https://`

## 配置说明
| 配置项 | 默认值 | 说明 |
|---|---|---|
| `manage.apiKey` | 空 | 管理接口（`/manage/**`）鉴权密钥；为空则不鉴权（启动时会告警）。配置后请求需携带 `X-Api-Key: <key>`（或 `Authorization: Bearer <key>`） |
| `server.allowOrigins` | `*` | 允许跨域的来源，逗号分隔；建议生产环境收紧为前端域名 |
| `server.readTimeout` / `server.idleTimeout` | `30s` / `120s` | HTTP 服务读写/空闲超时 |
| `app.node` | `1` | 雪花 ID 机器节点，多实例部署时各实例需不同 |
| `app.debug` | `false` | 调试模式，开启后注册调试接口 |

其他约定：
- OSS 的 `endpoint` 不带协议时自动按 `https://` 访问；确需明文时显式写 `http://`
- `/manage/store/list` 返回的 `accessKeySecret` 为占位符 `******`；更新时原样传回表示不修改密钥
- 列表接口的 `orderBy` 仅接受该实体的真实字段名，非法字段返回 400

## 调用地址
适配超图Cesium
scene.open(
'http://localhost:8080/giservices/{自定义空间名称}/rest/realspace'
)

其他数据文件的请求地址：
http://localhost:8080/giservices/{自定义空间名称}/data/{文件}
如
http://localhost:8080/giservices/testSpace/data/roads.kml

超图加载矢量瓦片：
http://localhost:8080/giservices/vectortile/maps/{矢量瓦片信息名}

3dtiles地址
http://localhost:8080/giservices/3dt/{3dt瓦片信息名}/tileset.json