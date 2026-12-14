// Package snapshot 按原 Go 类型复制可变数据，保留共享引用和环。
package snapshot

import (
	"io"
	"math/big"
	"reflect"
	"sync"
	"time"
)

// Containers 复制容器及其元素，保留指针的身份。
func Containers(v any) any {
	if v == nil {
		return nil
	}
	return cloneValue(reflect.ValueOf(v), &cloneMemo{}).Interface()
}

// Data 还会复制指向普通数据的指针，保留锁、连接等不透明对象。
func Data[T any](v T) T {
	value := reflect.ValueOf(v)
	if !value.IsValid() {
		return v
	}
	return cloneValue(value, &cloneMemo{copyPointers: true}).Interface().(T)
}

// cloneKey 标识一个已经拷过的容器：同一个底层数组上的两个切片可以长度不同、互相包含，只按
// 指针（或把长度加到指针上）认会把它们认成一个。
type cloneKey struct {
	typ reflect.Type
	ptr uintptr
	len int
}

// cloneMemo 记下已经拷过的容器与它的拷贝（环与共享在拷贝里保持同样的形状）。
type cloneMemo struct {
	seen         map[cloneKey]reflect.Value
	copyPointers bool
}

func (m *cloneMemo) get(k cloneKey) (reflect.Value, bool) {
	c, ok := m.seen[k]
	return c, ok
}

func (m *cloneMemo) put(k cloneKey, c reflect.Value) {
	if m.seen == nil {
		m.seen = map[cloneKey]reflect.Value{}
	}
	m.seen[k] = c
}

// cloneValue 按原类型深拷 v。返回值的类型与 v 相同。
func cloneValue(v reflect.Value, memo *cloneMemo) reflect.Value {
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		// 动态值拷完还是它自己（标量不可变、指针 / 函数 / channel 共享）时原样返回，免得每个
		// 标量都重新装箱一次（JSON 形的载荷里绝大多数叶子是它们）
		if k := v.Elem().Kind(); isScalarKind(k) || k == reflect.Pointer && !memo.copyPointers || k == reflect.Func ||
			k == reflect.Chan || k == reflect.UnsafePointer {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(cloneValue(v.Elem(), memo))
		return out
	case reflect.Pointer:
		if !memo.copyPointers || v.IsNil() || v.Type().Implements(reflect.TypeFor[sync.Locker]()) ||
			v.Type().Implements(reflect.TypeFor[io.Closer]()) || !plainPointerTarget(v.Type().Elem()) {
			return v
		}
		key := cloneKey{typ: v.Type(), ptr: v.Pointer()}
		if c, ok := memo.get(key); ok {
			return c
		}
		c := reflect.New(v.Type().Elem())
		if c.Type() != v.Type() {
			c = c.Convert(v.Type())
		}
		memo.put(key, c)
		c.Elem().Set(cloneValue(v.Elem(), memo))
		return c
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		key := cloneKey{typ: v.Type(), ptr: v.Pointer(), len: v.Len()}
		if c, ok := memo.get(key); ok {
			return c
		}
		// 长度为 0 时 MakeSlice 给的也是非 nil 的空切片：空与 nil 在 JSON 里一个是 [] 一个是 null
		c := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		memo.put(key, c)
		if isScalarKind(v.Type().Elem().Kind()) {
			reflect.Copy(c, v)
			return c
		}
		for i := 0; i < v.Len(); i++ {
			c.Index(i).Set(cloneValue(v.Index(i), memo))
		}
		return c
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		key := cloneKey{typ: v.Type(), ptr: v.Pointer()}
		if c, ok := memo.get(key); ok {
			return c
		}
		c := reflect.MakeMapWithSize(v.Type(), v.Len())
		memo.put(key, c)
		it := v.MapRange()
		for it.Next() {
			c.SetMapIndex(it.Key(), cloneValue(it.Value(), memo))
		}
		return c
	case reflect.Array:
		if isScalarKind(v.Type().Elem().Kind()) {
			return v // 数组是值，Set 时整体复制
		}
		c := reflect.New(v.Type()).Elem()
		for i := 0; i < v.Len(); i++ {
			c.Index(i).Set(cloneValue(v.Index(i), memo))
		}
		return c
	case reflect.Struct:
		if memo.copyPointers {
			if copyValue := snapshotValueCopiers[v.Type()]; copyValue != nil {
				return copyValue(v)
			}
		}
		c := reflect.New(v.Type()).Elem()
		c.Set(v)
		cloneExportedFields(c, v, memo)
		return c
	}
	// 标量原样；函数、channel、unsafe 指针共享。
	return v
}

// 这些标准库类型的私有字段是数据表示。时间可按值复制，大数需要独立的底层字长数组。
// 按具体类型选择复制方法，避免执行标注里业务对象的序列化方法。
var snapshotValueCopiers = map[reflect.Type]func(reflect.Value) reflect.Value{
	reflect.TypeFor[time.Time](): func(v reflect.Value) reflect.Value { return v },
	reflect.TypeFor[big.Int](): func(v reflect.Value) reflect.Value {
		n := v.Interface().(big.Int)
		return reflect.ValueOf(*new(big.Int).Set(&n))
	},
	reflect.TypeFor[big.Rat](): func(v reflect.Value) reflect.Value {
		n := v.Interface().(big.Rat)
		return reflect.ValueOf(*new(big.Rat).Set(&n))
	},
	reflect.TypeFor[big.Float](): func(v reflect.Value) reflect.Value {
		n := v.Interface().(big.Float)
		return reflect.ValueOf(*new(big.Float).Copy(&n))
	},
}

// plainPointerTarget 排除含私有值状态的数据载体，避免复制锁、连接和其他不透明句柄。
// 字段里的引用由 cloneValue 逐个判定。数组和结构体字段会随值拷贝，需要在拷贝前核对。
func plainPointerTarget(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Chan, reflect.Func, reflect.UnsafePointer:
		// 拥有回调或通信端的对象（如 HTTP 客户端）也可能全是导出字段。
		return false
	case reflect.Array:
		return plainPointerTarget(t.Elem())
	case reflect.Struct:
		if snapshotValueCopiers[t] != nil {
			return true
		}
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() || !plainPointerTarget(f.Type) {
				return false
			}
		}
	}
	return true
}

// cloneExportedFields 把 src 的导出字段逐个深拷进 dst（dst 已是 src 的整体复制、可寻址）。嵌入的
// 结构体按值嵌入时递归进去：未导出的嵌入类型自己读写不了，但它下面的导出字段可以——reflect
// 给嵌入的未导出字段打的只读标记不往下传，跟 encoding/json 的可见性一致。
func cloneExportedFields(dst, src reflect.Value, memo *cloneMemo) {
	t := src.Type()
	for i := 0; i < src.NumField(); i++ {
		f := t.Field(i)
		switch {
		case f.IsExported():
			dst.Field(i).Set(cloneValue(src.Field(i), memo))
		case f.Anonymous && f.Type.Kind() == reflect.Struct:
			cloneExportedFields(dst.Field(i), src.Field(i), memo)
		}
	}
}

// isScalarKind 报这一种类的值是不是不可变的标量（原样共享即可）。
func isScalarKind(k reflect.Kind) bool {
	switch k {
	case reflect.Bool, reflect.String,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128:
		return true
	}
	return false
}
