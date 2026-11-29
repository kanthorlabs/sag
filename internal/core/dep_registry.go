package core

import (
	"fmt"
	"slices"
	"sync"
)

var depRegistry = struct {
	sync.RWMutex
	factories map[string]DependencyFactory
}{factories: map[string]DependencyFactory{}}

func RegisterDep(f DependencyFactory) {
	depRegistry.Lock()
	defer depRegistry.Unlock()
	kind := f.Kind()
	if _, exists := depRegistry.factories[kind]; exists {
		panic(fmt.Sprintf("core: dependency kind %q is already registered", kind))
	}
	depRegistry.factories[kind] = f
}

func LookupDep(kind string) (DependencyFactory, bool) {
	depRegistry.RLock()
	defer depRegistry.RUnlock()
	f, ok := depRegistry.factories[kind]
	return f, ok
}

func DepKinds() []string {
	depRegistry.RLock()
	defer depRegistry.RUnlock()
	kinds := make([]string, 0, len(depRegistry.factories))
	for k := range depRegistry.factories {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return kinds
}
