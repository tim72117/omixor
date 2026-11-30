package office

import (
	"sync"

	"omixor-core/service"
)

// registry 一個核心 service 一份:每個組織一個 Hub(第一次有成員用到時才建),資料夾與 places.json 快取共用一份。
// HTTP 路由與 MCP 工具用同一份(registryOf),所以同一個組織下命令與看狀態看到的是同一個 Hub;
// 組織之間完全隔離(命令、檢視器連線、角色狀態、命令紀錄都不共用)。
// Hub 建立前呼叫端一定已經通過組織成員檢查(RequireViewer 對不存在的組織回 404),所以 Hub 數量不會超過組織數。
type registry struct {
	src *dirSource
	opt Options

	mu   sync.Mutex
	hubs map[string]*Hub
}

func newRegistry(opt Options) *registry {
	if opt.src == nil {
		opt.src = newDirSource(opt.Dir, opt.Logf)
	}
	return &registry{src: opt.src, opt: opt, hubs: map[string]*Hub{}}
}

// hub 這個組織的 Hub(沒有就建)
func (r *registry) hub(org string) *Hub {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.hubs[org]
	if h == nil {
		h = NewHub(r.opt)
		r.hubs[org] = h
	}
	return h
}

// defaultOptions 新 registry 的 Hub 設定(零值 = 預設);測試在建立 registry 之前改
var defaultOptions Options

var registries sync.Map // *service.Service → *registry

// registryOf 這個 service 的 registry(沒有就建);路由與工具共用
func registryOf(svc *service.Service) *registry {
	if v, ok := registries.Load(svc); ok {
		return v.(*registry)
	}
	v, _ := registries.LoadOrStore(svc, newRegistry(defaultOptions))
	return v.(*registry)
}
