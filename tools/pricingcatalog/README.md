# pricingcatalog

`pricingcatalog` 从两份保存在本地的原始响应生成 `plugins/meter/pricing/catalog.json`，即编译进二进制的内置价格与汇率。它只读本地文件，不联网；解析、裁剪与换算都调用计价插件导出的 `pricing.BuildSnapshot`，与运行时的在线刷新是同一套规则。同样的输入得到逐字节相同的输出。

## 用法

在仓库根目录运行：

```
go run ./tools/pricingcatalog \
  -catalog <models.dev 的 api.json> -catalog-fetched-at <抓取时刻> \
  -rates <欧洲央行的 eurofxref-daily.xml> -rates-fetched-at <抓取时刻> \
  -out plugins/meter/pricing/catalog.json
```

| 参数 | 内容 |
| --- | --- |
| `-catalog` | `https://models.dev/api.json` 的原始响应 |
| `-rates` | `https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml` 的原始响应 |
| `-catalog-fetched-at`、`-rates-fetched-at` | 两份响应各自的抓取时刻，RFC 3339 格式 |
| `-out` | 要写的快照文件，先写临时文件再改名 |

成功时打印条目数、汇率日期与快照的 SHA-256。参数缺失、文件读不到或内容无效时以退出码 2 结束，不改动 `-out`。

## 输出

- `catalog`：名单内 15 家原厂的模型价格，单位是每百万 token 的美元数，保留六位小数与上下文分档；转售商的价格、没有价格的模型以及用不到的字段都不保留。
- `fx`：欧洲央行的发布日期，以及 1 美元兑 11 种货币的数量。原始数据以欧元为基准，工具按有理数精确换算为美元基准，再四舍五入到六位小数。
- 两部分各记原始响应的网址、抓取时刻与 SHA-256。

## 更新内置数据

1. 把两份原始响应下载到仓库之外的目录，记下抓取时刻与 SHA-256，以及当时 `anomalyco/models.dev` 的提交号。原始响应不进仓库。
2. 用同样的参数运行两次，核对两次的 SHA-256 相同。
3. 同步更新根目录 `NOTICE` 中 `models.dev` 与 European Central Bank 两节的提交号、日期与 SHA-256。
4. 运行 `go test ./plugins/meter/pricing ./tools/pricingcatalog`。`catalog_data_test.go` 检查提供方名单、条目数、11 种货币与几个常用模型的价格。
