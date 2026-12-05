package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/PavluninVladimir/sema/server/internal/engine"
)

func jevEvaluate(ctx context.Context, eng *engine.Engine, samplePath string) error {
	if samplePath == "" {
		return fmt.Errorf("укажите JSON-файл выборки, например [{\"id\":12,\"label\":\"не спам\"},{\"id\":25,\"label\":\"спам\"}]")
	}
	data, err := os.ReadFile(samplePath)
	if err != nil {
		return err
	}
	var sample []engine.JevSample
	if err := json.Unmarshal(data, &sample); err != nil {
		return err
	}
	report, err := eng.RunJevEvaluation(ctx, sample)
	if err != nil {
		return err
	}
	output := json.NewEncoder(os.Stdout)
	output.SetIndent("", "  ")
	return output.Encode(report)
}
