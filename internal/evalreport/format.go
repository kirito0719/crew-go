package evalreport

import (
	"flag"
	"fmt"
	"math"
)

// PriceFlags 注册本地报价参数；每档独立配置，适用于同币种、同单价的任务组。
func PriceFlags(f *flag.FlagSet) *Prices {
	p := Unpriced()
	f.Float64Var(&p.Input, "input-price", -1, "每百万普通输入 token 的价格")
	f.Float64Var(&p.Output, "output-price", -1, "每百万输出 token 的价格")
	f.Float64Var(&p.Read, "cache-read-price", -1, "每百万缓存命中 token 的价格")
	f.Float64Var(&p.Write, "cache-write-price", -1, "每百万缓存写入 token 的价格")
	return &p
}

// Validate 拒绝非有限单价以及保留值 -1 以外的负数。
func (p Prices) Validate() error {
	for _, v := range []float64{p.Input, p.Output, p.Read, p.Write} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 && v != -1 {
			return fmt.Errorf("prices must be finite and nonnegative or -1 (unknown)")
		}
	}
	return nil
}
