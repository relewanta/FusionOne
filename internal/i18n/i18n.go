package i18n

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
)

type I18n struct {
	store   atomic.Value // Хранит map[string]interface{}
	rawJSON atomic.Value // Хранит []byte закэшированного JSON для ответов с 0 аллокаций
}

var defaultI18n = &I18n{}

func init() {
	defaultI18n.store.Store(make(map[string]interface{}))
	defaultI18n.rawJSON.Store([]byte("{}"))
}

func New(path string) (*I18n, error) {
	i := &I18n{}
	i.store.Store(make(map[string]interface{}))
	i.rawJSON.Store([]byte("{}"))
	if err := i.Load(path); err != nil {
		return nil, err
	}
	return i, nil
}

func (i *I18n) Load(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var newStore map[string]interface{}
	if err := json.Unmarshal(b, &newStore); err != nil {
		return err
	}
	// Атомарно подменяем словари
	i.store.Store(newStore)
	i.rawJSON.Store(b)
	return nil
}

func (i *I18n) Get(path string) string {
	store, ok := i.store.Load().(map[string]interface{})
	if !ok {
		return path
	}

	keys := strings.Split(path, ".")
	var current interface{} = store
	for _, k := range keys {
		if m, isMap := current.(map[string]interface{}); isMap {
			current = m[k]
		} else {
			return path
		}
	}
	if s, isStr := current.(string); isStr {
		return s
	}
	return path
}

func (i *I18n) Sprintf(path string, args ...interface{}) string {
	return fmt.Sprintf(i.Get(path), args...)
}

func (i *I18n) GetAll() map[string]interface{} {
	store, ok := i.store.Load().(map[string]interface{})
	if !ok {
		return make(map[string]interface{})
	}

	res := make(map[string]interface{}, len(store))
	for k, v := range store {
		res[k] = v
	}
	return res
}

func (i *I18n) GetRawJSON() []byte {
	if bytes, ok := i.rawJSON.Load().([]byte); ok {
		return bytes
	}
	return []byte("{}")
}

// Глобальные функции
func Load(path string) error                          { return defaultI18n.Load(path) }
func Get(path string) string                          { return defaultI18n.Get(path) }
func Sprintf(path string, args ...interface{}) string { return defaultI18n.Sprintf(path, args...) }
func GetAll() map[string]interface{}                  { return defaultI18n.GetAll() }
func GetRawJSON() []byte                              { return defaultI18n.GetRawJSON() }
