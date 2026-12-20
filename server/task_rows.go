package main

import (
	"fmt"
	"maps"
)

func validateTaskRows(config Configuration) error {
	if len(config.Rows) == 0 {
		return nil
	}
	if len(config.Rows) > 50 || len(encoded(config)) > 65536 {
		return badRequest("单个任务最多 50 行，参数合计不能超过 64 KiB")
	}
	for i, row := range config.Rows {
		if len(row) == 0 || len(row) > 64 {
			return badRequest(fmt.Sprintf("第 %d 行须包含 1 至 64 个变量", i+1))
		}
		for name, value := range row {
			if !varNamePattern.MatchString(name) || len(value) > 4096 {
				return badRequest(fmt.Sprintf("第 %d 行变量名无效或值超过 4096 字节", i+1))
			}
		}
	}
	return nil
}

// Snapshot the merged variables at enqueue time. Existing devices and retries
// receive ordinary items and never need access to the original data set.
func appendTaskRows(items []Item, item Item, debug bool) ([]Item, error) {
	if err := validateTaskRows(item.Configuration); err != nil {
		return nil, err
	}
	rows := item.Configuration.Rows
	if len(rows) == 0 {
		return append(items, item), nil
	}
	if debug && len(rows) > 1 {
		return nil, badRequest("调试仅支持一行参数，请先保留要调试的一行")
	}
	if len(items)+len(rows) > 50 {
		return nil, badRequest("展开数据后一次最多运行 50 个任务")
	}
	for i, row := range rows {
		entry := item
		entry.Name = fmt.Sprintf("%s · 第 %d 行", item.Name, i+1)
		entry.Configuration.Rows = nil
		entry.Configuration.Vars = make(map[string]string)
		maps.Copy(entry.Configuration.Vars, item.Configuration.Vars)
		maps.Copy(entry.Configuration.Vars, row)
		items = append(items, entry)
	}
	return items, nil
}
