# Beango

将支付宝/微信交易账单转换为 [Beancount](https://beancount.github.io/) 格式的纯 Go 工具。支持 **CLI 命令行** 和 **Web 界面** 两种使用方式。

## 快速开始

### CLI 模式

```bash
# 转换支付宝账单
beango -type alipay alipay_record.csv

# 转换微信账单
beango -type wechat wechat_record.xlsx

# 指定输出目录
beango -type alipay alipay_record.csv -output ./my-bean

# 合并模式（追加到已有 bean 文件）
beango -type wechat wechat_record.xlsx -merge

# 全量确认（标记全部为已确认 *）
beango -type alipay alipay_record.csv -p

# 解析 Binance Spot ZIP/CSV（先 dry-run）
beango -type binance "<binance-spot-export.zip>" --dry-run

# Binance API 同步（只读 API Key 从环境变量读取）
beango -type binance -sync --from 2020-01-01 --to 2026-12-31 --symbols BTCUSDT,ETHUSDT
```

Binance 使用商品/FIFO 记账，资产使用 `Assets:Binance:<币种>`。设置 `BINANCE_API_KEY`、`BINANCE_API_SECRET`，网络受限时设置 `HTTPS_PROXY`。API 导入应输出到暂存目录，再与账本按来源编号及跨渠道付款核对；不要直接覆盖账本。

```sh
# C2C 指定本次订单实际使用的法币账户；若付款账户不一致，应分开核对
beango -type binance -sync --c2c-only --c2c-account Assets:AliPay:Balance --from 2026-12-01 --to 2026-12-14 --dry-run
# USDⓈ-M 合约，成交品种从流水发现，也可额外指定
beango -type binance -sync --futures-only --futures-transfer-account Assets:Binance:USDT --symbols BTCUSDT --from 2026-12-01 --to 2026-12-14 --dry-run
```

C2C API 仅提供近六个月数据，分段和分页读取；币种或手续费无法处理时会中止。合约资金流水仅提供近三个月数据，查询以六天为一段，并在单段达到 1000 条时继续拆分；成交手续费及已实现盈亏必须与资金流水逐笔对账。合约划转的对方账户无法由资金流水确定；仅在确认全部 USDT 划转均使用该账户时指定 `--futures-transfer-account`，否则工具会中止并要求人工核对。清算费用计入 `Expenses:Crypto:Fees:Liquidation`，其他尚未支持的流水类型会中止。合约 CSV 暂时只识别并诊断。

### Web 模式

```bash
# 直接运行，启动 Web 服务器（默认端口 10777）
beango
```

浏览器打开 `http://localhost:10777`，上传账单文件即可转换。

## 配置文件

所有配置均为 YAML 文件，存放在 `config/` 目录下：

| 文件                       | 用途                                                |
| -------------------------- | --------------------------------------------------- |
| `config/account_map.yml`   | 关键词 → Beancount 账户映射（交易分类、支付方式等） |
| `config/beango.yml`        | 全局设置（输出目录等）                              |
| `config/commodity_map.yml` | 商品关键词 → 交易类型映射（支出/收入/跳过）         |

### account_map.yml

通过关键词将交易匹配到对应的 Beancount 账户。支持三种映射类型：

- `asset`：资产/负债账户（如银行卡、支付宝余额、花呗）
- `expense`：支出分类
- `income`：收入分类

可在 Web 界面中在线管理映射，或直接编辑 YAML 文件。

### beango.yml

所有运行参数（输出目录、端口、静态目录、配置文件位置、兜底账户等）均从 `beango.yml` 读取，代码中不写死：

```yaml
beango:
  outputFolder: "./test/out" # 输出根目录（转换输出、中间文件与日志均在此）
  defaultFolder: "0-default" # 普通交易子目录
  securitFolder: "1-securities" # 证券交易子目录
  serverPort: "10777" # Web 服务端口
  webDir: "./web/dist" # 前端静态资源目录
  configFolder: "./config" # 配置文件目录
  accountMapFile: "account_map.yml" # 账户映射文件名
  commodityMapFile: "commodity_map.yml" # 商品映射文件名
  defaultExpenseAccount: "Expenses:Other" # 未匹配支出兜底账户
  defaultIncomeAccount: "Income:Other" # 未匹配收入兜底账户
  defaultAssetAccount: "Assets:Other" # 未匹配资产/负债兜底账户
```

> 说明：`beango.yml` 是引导配置，其路径按顺序探测——优先 `config/beango.yml`，找不到则回退当前目录的 `./beango.yml`（便于独立分发的可执行文件就地读取配置）；其余路径、端口、兜底账户均由该配置驱动。

## 开发

### 环境要求

- Go 1.24+
- Node.js 22+（前端开发）
- pnpm（前端包管理）

### 构建

```powershell
# 完整构建（前端 + 后端）
.\scripts\build.ps1

# 仅构建后端
.\scripts\build.ps1 -BackendOnly

# 仅构建前端
.\scripts\build.ps1 -FrontendOnly
```

### 开发模式

```powershell
# 同时启动前后端开发服务器
.\scripts\dev.ps1
```

### 测试

```powershell
.\scripts\test.ps1
```

### Docker

```bash
# 构建镜像
docker build -t beango-local .

# 启动
docker-compose up -d
```

## 项目结构

```
beango/
├── config/            # YAML 配置文件
│   ├── account_map.yml
│   ├── beango.yml
│   └── commodity_map.yml
├── model/             # 数据模型 & 配置读写
├── service/           # 业务逻辑（转换管线 + CLI）
├── routes/            # Web API 路由
├── middleware/         # Gin 中间件
├── utils/             # 工具函数
├── beango-web/        # Vue.js 前端
├── scripts/           # 构建/开发/测试脚本
│   └── sql/           # 数据库初始化脚本 (init.sql)
├── test/              # 测试数据与输出 (test/out 为输出根目录)
├── main.go            # 入口（CLI/Web 模式分发）
├── Dockerfile
└── docker-compose.yaml
```

## 转换流程

```
支付宝 CSV (GBK) ──→ UTF8 ──→ CSV 解析 ──→ TransAlipay ──→ .bean 文件
微信 Excel       ──→ 清洗 ──→ 行解析   ──→ TransWechat ──→ .bean 文件
```

转换后的 `.bean` 文件输出到 `outputFolder` 配置目录（默认 `./test/out`），按 `年份/月份/` 目录结构组织，可直接被 Beancount 主文件 `include`。每条交易带 `bill:`（alipay/wechat）来源标记，转账/还款条目带 `chain:` 资金链路元数据，未匹配账户兜底为 `Equity:Uncategorized` 并标 `!`；`-p/--pass` 可强制全部标 `*`。原始账单归档在 `outputFolder/raw/<来源>/<日期>/` 下，便于回放与对账。
