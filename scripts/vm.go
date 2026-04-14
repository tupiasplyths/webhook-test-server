package scripts

import (
	"fmt"
	"time"

	"github.com/robertkrimen/otto"
)

type Request struct {
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Query   map[string]string `json:"query"`
}

type Response struct {
	Status  int               `json:"status"`
	Body    string            `json:"body"`
	Headers map[string]string `json:"headers"`
}

func Execute(script string, req *Request) *Response {
	vm := otto.New()
	vm.SetStackDepthLimit(32)

	reqObj, err := vm.ToValue(map[string]interface{}{
		"method":  req.Method,
		"headers": req.Headers,
		"body":    req.Body,
		"query":   req.Query,
	})
	if err != nil {
		return &Response{Status: 500, Body: fmt.Sprintf("error preparing request: %v", err), Headers: map[string]string{}}
	}

	vm.Set("request", reqObj)

	vm.Set("log", func(call otto.FunctionCall) otto.Value {
		fmt.Println(call.ArgumentList)
		return otto.UndefinedValue()
	})

	done := make(chan struct{})
	var result otto.Value
	var execErr error

	go func() {
		defer close(done)
		wrapped := "(function() { " + script + " })()"
		result, execErr = vm.Run(wrapped)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		vm.Interrupt <- func() {
			panic("script timeout")
		}
		return &Response{Status: 504, Body: "script execution timed out (5s)", Headers: map[string]string{}}
	}

	if execErr != nil {
		return &Response{Status: 500, Body: fmt.Sprintf("script error: %v", execErr), Headers: map[string]string{}}
	}

	if result.IsUndefined() || result.IsNull() {
		return &Response{Status: 200, Body: "ok", Headers: map[string]string{}}
	}

	exported, err := result.Export()
	if err != nil {
		return &Response{Status: 200, Body: result.String(), Headers: map[string]string{}}
	}

	switch v := exported.(type) {
	case map[string]interface{}:
		resp := &Response{Headers: map[string]string{}}
		if status, ok := v["status"]; ok {
			if s, ok := status.(int64); ok {
				resp.Status = int(s)
			} else if s, ok := status.(float64); ok {
				resp.Status = int(s)
			}
		}
		if resp.Status == 0 {
			resp.Status = 200
		}
		if body, ok := v["body"]; ok {
			resp.Body = fmt.Sprintf("%v", body)
		}
		if headers, ok := v["headers"]; ok {
			if h, ok := headers.(map[string]interface{}); ok {
				for k, val := range h {
					resp.Headers[k] = fmt.Sprintf("%v", val)
				}
			}
		}
		return resp
	case string:
		return &Response{Status: 200, Body: v, Headers: map[string]string{}}
	default:
		return &Response{Status: 200, Body: fmt.Sprintf("%v", v), Headers: map[string]string{}}
	}
}
