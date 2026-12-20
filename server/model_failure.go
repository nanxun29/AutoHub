package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
)

type modelFailure struct {
	Kind  string
	Hint  string
	Retry bool
}

type modelTransportError struct{ cause error }

func (e *modelTransportError) Unwrap() error { return e.cause }
func (e *modelTransportError) Error() string { return classifyTransport(e.cause).Hint }

func classifyTransport(err error) modelFailure {
	var dns *net.DNSError
	var n net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return modelFailure{"cancelled", "模型请求已取消", false}
	case errors.As(err, &dns) && dns.IsNotFound:
		return modelFailure{"dns", "找不到模型服务，请检查接口域名", false}
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &n) && n.Timeout():
		return modelFailure{"timeout", "模型响应超时，请检查服务状态或缩短输入", true}
	case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET):
		return modelFailure{"interrupted", "模型连接中断，请检查网络后重试", true}
	default:
		return modelFailure{"network", "无法连接模型，请检查服务地址、网络和证书", false}
	}
}

func classifyProvider(e *modelHTTPError) modelFailure {
	text := strings.ToLower(e.body)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(text, w) {
				return true
			}
		}
		return false
	}
	switch {
	case e.status == 401 || has("invalid_api_key", "invalid api key"):
		return modelFailure{"authentication", "模型认证失败，请检查 API 密钥", false}
	case e.status == 402 || has("insufficient_quota", "insufficient balance", "quota_exceeded", "余额不足", "额度已用尽"):
		return modelFailure{"quota", "模型额度不足，请检查余额和配额", false}
	case e.status == 403:
		return modelFailure{"permission", "模型拒绝访问，请检查账号权限和模型授权", false}
	case e.status == 404 || has("model_not_found"):
		return modelFailure{"model", "找不到模型或接口，请核对模型名称和服务地址", false}
	case e.status == 429 || has("rate_limit_exceeded"):
		return modelFailure{"rate_limit", "模型请求受限，请降低频率或稍后再试", true}
	case e.status == 408 || e.status == 504:
		return modelFailure{"timeout", "模型接口响应超时，请稍后重试", true}
	case e.status >= 500:
		return modelFailure{"provider", "模型服务暂时不可用，请稍后重试", e.status != 501 && e.status != 505}
	case has("content_filter", "content_policy_violation"):
		return modelFailure{"filtered", "模型服务拒绝处理这次内容，请检查请求", false}
	case overflowText(text):
		return modelFailure{"context", "输入超过上下文上限，请压缩对话或减少附件", false}
	case e.status == 413:
		return modelFailure{"size", "请求体过大，请减少图片或附件", false}
	case has("tool_choice", "function calling", "unsupported tools"):
		return modelFailure{"tools", "模型不支持当前工具调用方式，请检查模型能力", false}
	default:
		return modelFailure{"request", "模型未接受请求，请检查模型配置和参数", false}
	}
}

func (e *modelHTTPError) Error() string {
	f := classifyProvider(e)
	if e.status < 400 {
		return f.Hint
	}
	return fmt.Sprintf("%s（HTTP %d）", f.Hint, e.status)
}
func modelFailureFor(err error) modelFailure {
	var e *modelHTTPError
	if errors.As(err, &e) {
		return classifyProvider(e)
	}
	return classifyTransport(err)
}
