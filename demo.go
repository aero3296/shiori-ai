package main

import (
	"fmt"
	"strings"
)

var samples = []struct{ title, category, tags, body string }{
	{"把阅读笔记变成长期记忆", "学习方法", "阅读 学习 记忆", "合上书后，先写下三个还记得的观点，再回到原文检查遗漏。隔天尝试用自己的话重述，并在一周后用实际问题检验理解。"},
	{"城市里的小型雨水花园", "自然观察", "城市生态 园艺 雨水", "浅洼地能够收集屋顶径流，原生植物的根系有助于雨水渗入土壤。观察暴雨后的积水时长，可以帮助调整花园的排水设计。"},
	{"一条慢查询的排查笔记", "工程实践", "数据库 索引 性能", "先记录真实查询耗时和返回行数，再阅读执行计划定位扫描范围。建立联合索引后，应比较读写成本，并留意数据分布变化。"},
	{"留白如何改变阅读节奏", "视觉设计", "排版 设计 可读性", "段落间距表达内容之间的关系，合适的行宽让视线更容易回到下一行。移动端应通过真实文本检查字号和行高。"},
	{"手冲咖啡的变量实验", "日常生活", "咖啡 实验 记录", "保持豆量和水温一致，每一次只改变研磨粗细。盲评风味并记录萃取时长，有助于找到适合自己口味的参数。"},
	{"用步行认识一座城市", "旅行", "城市漫步 旅行 观察", "沿河走一段路，记录桥下空间和沿途的公共座椅。换一个时间再次经过，观察人群如何改变街道的使用方式。"},
	{"等待提取的动态网页", "其他", "", ""},
}

func (a *app) seed() error {
	for n, s := range samples {
		if err := a.save(Item{ID: n + 1, Title: s.title, URL: fmt.Sprintf("https://example.org/reading/%d", n+1), Body: s.body}); err != nil {
			return err
		}
	}
	return nil
}
func example(body string) Analysis {
	for _, s := range samples {
		if s.body == body {
			return Analysis{Summary: s.body, Category: s.category, Tags: strings.Fields(s.tags), Points: strings.Split(strings.TrimSuffix(body, "。"), "。")}
		}
	}
	return Analysis{}
}
