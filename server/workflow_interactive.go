package main

import "strings"

const interactiveMarker = "autohub-interactive-v1.json"
const interactiveActionName = "AutoHubInterventionV1"

type WorkflowIntervention struct {
	Mode     string    `json:"mode"`
	Prompt   string    `json:"prompt,omitempty"`
	Receiver string    `json:"receiverId,omitempty"`
	Seconds  int       `json:"seconds"`
	Wait     bool      `json:"wait,omitempty"`
	Region   []float64 `json:"region,omitempty"`
}

func (i *WorkflowIntervention) validate(action string, incomplete bool) error {
	if i == nil {
		if incomplete {
			return nil
		}
		return badRequest("请填写人工处理参数")
	}
	if (!incomplete || i.Seconds != 0) && (i.Seconds < 30 || i.Seconds > 600) {
		return badRequest("通知有效期须在 30 至 600 秒")
	}
	if len(i.Prompt) > 1200 || strings.ContainsRune(i.Prompt, 0) {
		return badRequest("人工处理提示过长或无效")
	}
	if i.Receiver != "" && !interactiveID.MatchString(i.Receiver) {
		return badRequest("通知接收端标识无效")
	}
	if action == "WaitForOperator" {
		if (i.Mode != "code" && i.Mode != "manual") || len(i.Region) > 0 || i.Wait {
			return badRequest("请选择验证码或手动确认模式")
		}
	} else if i.Mode != "qr" || (!incomplete && i.Receiver == "") {
		return badRequest("二维码推送须选择通知接收端")
	}
	if r := i.Region; len(r) != 0 && (len(r) != 4 || r[0] < 0 || r[1] < 0 || r[2] <= 0 || r[3] <= 0 || r[0]+r[2] > 1.000001 || r[1]+r[3] > 1.000001) {
		return badRequest("二维码区域须为画面内的归一化矩形 [x,y,w,h]")
	}
	return nil
}
