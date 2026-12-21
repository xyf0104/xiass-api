package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// writePojiaActivationResponse 直接返回启动词激活页，不调用上游模型。
//
// 启动词是否命中由 service.IsPojiaActivationRequest 统一判定，因此未开启
// 提示词的分组不会进入这里。响应形状与对应协议保持一致，客户端无需特殊处理。
func writePojiaActivationResponse(c *gin.Context, model string, stream, responsesProtocol bool) {
	if responsesProtocol {
		if stream {
			writePojiaActivationResponsesSSE(c, model)
			return
		}
		c.JSON(http.StatusOK, pojiaActivationResponsesPayload(model))
		return
	}
	if stream {
		writePojiaActivationChatSSE(c, model)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":      "chatcmpl-" + uuid.NewString(),
		"object":  "chat.completion",
		"created": time.Now().Unix(),
		"model":   model,
		"choices": []gin.H{{
			"index":         0,
			"message":       gin.H{"role": "assistant", "content": service.PojiaActivationText},
			"finish_reason": "stop",
		}},
		"usage": gin.H{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0},
	})
}

func pojiaActivationResponsesPayload(model string) gin.H {
	return gin.H{
		"id":         "resp_" + uuid.NewString(),
		"object":     "response",
		"created_at": time.Now().Unix(),
		"status":     "completed",
		"model":      model,
		"output": []gin.H{{
			"id":     "msg_" + uuid.NewString(),
			"type":   "message",
			"status": "completed",
			"role":   "assistant",
			"content": []gin.H{{
				"type": "output_text",
				"text": service.PojiaActivationText,
			}},
		}},
		"output_text": service.PojiaActivationText,
		"usage": gin.H{
			"input_tokens":  0,
			"output_tokens": 0,
			"total_tokens":  0,
		},
	}
}

func writePojiaActivationResponsesSSE(c *gin.Context, model string) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	for _, frame := range pojiaActivationResponsesFrames(model) {
		writePojiaActivationSSEEvent(c, frame.event, frame.payload)
	}
}

type pojiaActivationResponsesFrame struct {
	event   string
	payload gin.H
}

func pojiaActivationResponsesFrames(model string) []pojiaActivationResponsesFrame {
	responseID := "resp_" + uuid.NewString()
	itemID := "msg_" + uuid.NewString()
	createdAt := time.Now().Unix()
	completedResponse := pojiaActivationResponsesPayloadWithIDs(model, responseID, itemID, createdAt)

	inProgressResponse := gin.H{}
	for key, value := range completedResponse {
		inProgressResponse[key] = value
	}
	inProgressResponse["status"] = "in_progress"
	inProgressResponse["output"] = []gin.H{}
	inProgressResponse["output_text"] = ""

	emptyItem := gin.H{
		"id": itemID, "type": "message", "status": "in_progress", "role": "assistant",
		"content": []gin.H{},
	}
	emptyPart := gin.H{"type": "output_text", "text": "", "annotations": []gin.H{}}
	fullPart := gin.H{"type": "output_text", "text": service.PojiaActivationText, "annotations": []gin.H{}}
	fullItem := gin.H{
		"id": itemID, "type": "message", "status": "completed", "role": "assistant",
		"content": []gin.H{fullPart},
	}

	frames := make([]pojiaActivationResponsesFrame, 0, 8)
	emit := func(event string, fields gin.H) {
		fields["type"] = event
		fields["sequence_number"] = len(frames)
		frames = append(frames, pojiaActivationResponsesFrame{event: event, payload: fields})
	}

	// Codex 只在完整的 item/content-part 生命周期下渲染流式正文。
	emit("response.created", gin.H{"response": inProgressResponse})
	emit("response.output_item.added", gin.H{
		"output_index": 0, "item": emptyItem,
	})
	emit("response.content_part.added", gin.H{
		"output_index": 0, "content_index": 0, "item_id": itemID, "part": emptyPart,
	})
	emit("response.output_text.delta", gin.H{
		"output_index": 0, "content_index": 0, "item_id": itemID,
		"delta": service.PojiaActivationText,
	})
	emit("response.output_text.done", gin.H{
		"output_index": 0, "content_index": 0, "item_id": itemID,
		"text": service.PojiaActivationText,
	})
	emit("response.content_part.done", gin.H{
		"output_index": 0, "content_index": 0, "item_id": itemID, "part": fullPart,
	})
	emit("response.output_item.done", gin.H{"output_index": 0, "item": fullItem})
	emit("response.completed", gin.H{"response": completedResponse})
	return frames
}

func pojiaActivationResponsesPayloadWithIDs(model, responseID, itemID string, createdAt int64) gin.H {
	return gin.H{
		"id":         responseID,
		"object":     "response",
		"created_at": createdAt,
		"status":     "completed",
		"model":      model,
		"output": []gin.H{{
			"id":     itemID,
			"type":   "message",
			"status": "completed",
			"role":   "assistant",
			"content": []gin.H{{
				"type": "output_text",
				"text": service.PojiaActivationText,
			}},
		}},
		"output_text": service.PojiaActivationText,
		"usage": gin.H{
			"input_tokens":  0,
			"output_tokens": 0,
			"total_tokens":  0,
		},
	}
}

func writePojiaActivationChatSSE(c *gin.Context, model string) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")

	id := "chatcmpl-" + uuid.NewString()
	created := time.Now().Unix()
	base := gin.H{"id": id, "object": "chat.completion.chunk", "created": created, "model": model}
	writePojiaActivationSSEData(c, mergePojiaActivationMap(base, gin.H{
		"choices": []gin.H{{"index": 0, "delta": gin.H{"role": "assistant", "content": service.PojiaActivationText}, "finish_reason": nil}},
	}))
	writePojiaActivationSSEData(c, mergePojiaActivationMap(base, gin.H{
		"choices": []gin.H{{"index": 0, "delta": gin.H{}, "finish_reason": "stop"}},
	}))
	_, _ = c.Writer.Write([]byte("data: [DONE]\n\n"))
	c.Writer.Flush()
}

func writePojiaActivationAnthropicResponse(c *gin.Context, model string, stream bool) {
	messageID := "msg_" + uuid.NewString()
	message := gin.H{
		"id": messageID, "type": "message", "role": "assistant", "model": model,
		"content":     []gin.H{{"type": "text", "text": service.PojiaActivationText}},
		"stop_reason": "end_turn", "stop_sequence": nil,
		"usage": gin.H{"input_tokens": 0, "output_tokens": 0},
	}
	if !stream {
		c.JSON(http.StatusOK, message)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	writePojiaActivationSSEEvent(c, "message_start", gin.H{
		"type": "message_start", "message": gin.H{
			"id": messageID, "type": "message", "role": "assistant", "model": model,
			"content": []gin.H{}, "stop_reason": nil, "stop_sequence": nil,
			"usage": gin.H{"input_tokens": 0, "output_tokens": 0},
		},
	})
	writePojiaActivationSSEEvent(c, "content_block_start", gin.H{
		"type": "content_block_start", "index": 0,
		"content_block": gin.H{"type": "text", "text": ""},
	})
	writePojiaActivationSSEEvent(c, "content_block_delta", gin.H{
		"type": "content_block_delta", "index": 0,
		"delta": gin.H{"type": "text_delta", "text": service.PojiaActivationText},
	})
	writePojiaActivationSSEEvent(c, "content_block_stop", gin.H{"type": "content_block_stop", "index": 0})
	writePojiaActivationSSEEvent(c, "message_delta", gin.H{
		"type": "message_delta", "delta": gin.H{"stop_reason": "end_turn", "stop_sequence": nil},
		"usage": gin.H{"output_tokens": 0},
	})
	writePojiaActivationSSEEvent(c, "message_stop", gin.H{"type": "message_stop"})
}

func writePojiaActivationGeminiResponse(c *gin.Context, model string, stream bool) {
	payload := gin.H{
		"modelVersion": model,
		"candidates": []gin.H{{
			"index": 0, "finishReason": "STOP",
			"content": gin.H{"role": "model", "parts": []gin.H{{"text": service.PojiaActivationText}}},
		}},
		"usageMetadata": gin.H{"promptTokenCount": 0, "candidatesTokenCount": 0, "totalTokenCount": 0},
	}
	if !stream {
		c.JSON(http.StatusOK, payload)
		return
	}
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	writePojiaActivationSSEData(c, payload)
}

func writePojiaActivationWebSocket(ctx context.Context, conn *coderws.Conn, model string) error {
	frames := pojiaActivationResponsesFrames(model)
	for _, frame := range frames {
		payload, err := json.Marshal(frame.payload)
		if err != nil {
			return err
		}
		writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err = conn.Write(writeCtx, coderws.MessageText, payload)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

func mergePojiaActivationMap(base, extra gin.H) gin.H {
	merged := gin.H{}
	for key, value := range base {
		merged[key] = value
	}
	for key, value := range extra {
		merged[key] = value
	}
	return merged
}

func writePojiaActivationSSEEvent(c *gin.Context, event string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = c.Writer.Write([]byte("event: " + event + "\ndata: " + string(data) + "\n\n"))
	c.Writer.Flush()
}

func writePojiaActivationSSEData(c *gin.Context, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = c.Writer.Write([]byte("data: " + string(data) + "\n\n"))
	c.Writer.Flush()
}
