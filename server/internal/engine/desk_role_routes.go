package engine

import (
	"fmt"
	"strings"
)

const defaultSpareKey = "llm.default_spare"

func (e *Engine) DefaultSpare() string {
	name := e.store.Setting(defaultSpareKey, roleNoneName)
	if name == e.ActiveProvider() || !e.hasProvider(name) {
		return roleNoneName
	}
	return name
}
func (e *Engine) SetDefaultSpare(name string) error {
	if name != roleNoneName {
		c, ok := e.modelConfOf(name)
		if !ok || !e.hasProvider(name) || name == e.ActiveProvider() || !TextCandidate(c.Type, c.BaseURL, c.Model) {
			return fmt.Errorf("выберите другую текстовую модель для резерва")
		}
	}
	return e.store.SetSetting(defaultSpareKey, name)
}

func ImageGenerator(id string) bool {
	id = strings.ToLower(id)
	for _, key := range []string{"gpt-image", "dall-e", "stable-diffusion", "sdxl", "flux.", "flux-", "qwen-image", "z-image", "text-to-image", "imagen-", "imagegen", "image-gen"} {
		if strings.Contains(id, key) {
			return true
		}
	}
	return false
}
func LocalVectorModel(kind, base, id string) bool {
	return kind == "openai" && coreLoopback(base) && embeddingName(id)
}

const vectorConnection = "embed.connection"

func (e *Engine) VectorConnection() string { return e.store.Setting(vectorConnection, "") }
func (e *Engine) embeddingKey(base string) string {
	if name := e.VectorConnection(); name != "" {
		if c, ok := e.modelConfOf(name); ok && strings.TrimRight(c.BaseURL, "/") == strings.TrimRight(base, "/") && coreLoopback(base) {
			return e.keyFor(c)
		}
		return ""
	}
	return e.conf.Embeddings.Key()
}
func (e *Engine) SelectVector(name string) error {
	c, ok := e.modelConfOf(name)
	if !ok || !e.hasProvider(name) || !LocalVectorModel(c.Type, c.BaseURL, c.Model) {
		return fmt.Errorf("локальная модель эмбеддингов недоступна")
	}
	_, err := e.setVector(c.Model, c.BaseURL, name)
	return err
}
