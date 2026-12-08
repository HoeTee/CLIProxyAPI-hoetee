package config

import (
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v7/internal/arkplan"
)

func arkPlanEntry(models ...OpenAICompatibilityModel) OpenAICompatibility {
	return OpenAICompatibility{Name: "ark", Protocol: arkplan.Protocol, BaseURL: "https://ark.cn-beijing.volces.com/api/plan/v3",
		ArkPlan: &arkplan.Settings{AccountID: "fixture-account"}, Models: models}
}

func arkModel(name, alias string, operation ModelOperation) OpenAICompatibilityModel {
	return OpenAICompatibilityModel{Name: name, Alias: alias, Operations: []ModelOperation{operation}}
}

func TestArkAgentPlanAcceptsAllFiveModalities(t *testing.T) {
	entry := arkPlanEntry(
		arkModel("doubao-seed-2.1-pro", "seed", OperationChat),
		arkModel("kimi-k3", "", OperationChat),
		arkModel("doubao-seedream-5.0-flash", "flash", OperationImageGeneration),
		arkModel("doubao-seedream-5.0-pro", "pro", OperationImageGeneration),
		arkModel("doubao-seedream-5.5", "5.5", OperationImageGeneration),
		arkModel(arkplan.PlanEmbeddingModel, "text", OperationEmbeddings),
		arkModel(arkplan.PlanEmbeddingModel, "joint", OperationMultimodalEmbeddings),
		arkModel(arkplan.EmbeddingModel, "versioned", OperationEmbeddings),
		arkModel("doubao-seedance-2.0", "render", OperationVideoGeneration),
		arkModel(arkplan.SpeechModel, "tts", OperationSpeech),
		arkModel(arkplan.ASRModel, "asr", OperationTranscription),
		arkModel(arkplan.ASRModel, "live", OperationRealtimeAudio),
	)
	if err := entry.validateOperations(); err != nil {
		t.Fatalf("a five-modality Agent Plan connection was rejected: %v", err)
	}
	for _, model := range arkplan.ChatModels() {
		if err := arkPlanEntry(arkModel(model, "", OperationChat)).validateOperations(); err != nil {
			t.Errorf("chat model %s was rejected: %v", model, err)
		}
	}
}

func TestArkPAYGAcceptsEmbeddingModelsOnly(t *testing.T) {
	for _, model := range []string{arkplan.EmbeddingModel, arkplan.PlanEmbeddingModel} {
		entry := OpenAICompatibility{Name: "payg", Protocol: arkplan.EmbeddingProtocol, BaseURL: arkplan.EmbeddingBaseURL,
			ArkPAYG: &arkplan.EmbeddingPAYGSettings{AccountID: "fixture-account"},
			Models:  []OpenAICompatibilityModel{arkModel(model, "text", OperationEmbeddings), arkModel(model, "joint", OperationMultimodalEmbeddings)}}
		if err := entry.validateOperations(); err != nil {
			t.Errorf("PAYG embedding model %s was rejected: %v", model, err)
		}
	}
	entry := OpenAICompatibility{Name: "payg", Protocol: arkplan.EmbeddingProtocol, BaseURL: arkplan.EmbeddingBaseURL,
		ArkPAYG: &arkplan.EmbeddingPAYGSettings{AccountID: "fixture-account"}}
	for name, models := range map[string][]OpenAICompatibilityModel{
		"chat on PAYG":       {arkModel(arkplan.EmbeddingModel, "", OperationChat)},
		"image on PAYG":      {arkModel(arkplan.Model, "", OperationImageGeneration)},
		"unsupported model":  {arkModel("doubao-embedding-large", "", OperationEmbeddings)},
		"two operations":     {{Name: arkplan.EmbeddingModel, Operations: []ModelOperation{OperationEmbeddings, OperationMultimodalEmbeddings}}},
		"no operation":       {{Name: arkplan.EmbeddingModel}},
		"legacy image flag":  {{Name: arkplan.EmbeddingModel, Image: true, Operations: []ModelOperation{OperationEmbeddings}}},
		"duplicate alias op": {arkModel(arkplan.EmbeddingModel, "same", OperationEmbeddings), arkModel(arkplan.PlanEmbeddingModel, "same", OperationEmbeddings)},
	} {
		entry.Models = models
		if err := entry.validateOperations(); err == nil {
			t.Errorf("%s: invalid PAYG rows were accepted", name)
		}
	}
}

func TestArkAgentPlanRejectsUnsupportedModelsAndOperations(t *testing.T) {
	for name, models := range map[string][]OpenAICompatibilityModel{
		"image model as chat":        {arkModel(arkplan.Model, "", OperationChat)},
		"chat model as image":        {arkModel("doubao-seed-2.1-pro", "", OperationImageGeneration)},
		"image model as embeddings":  {arkModel(arkplan.Model, "", OperationEmbeddings)},
		"unknown embedding model":    {arkModel("doubao-embedding-vision-999999", "", OperationEmbeddings)},
		"chat model as video":        {arkModel("glm-5.4", "", OperationVideoGeneration)},
		"speech model transcription": {arkModel(arkplan.SpeechModel, "", OperationTranscription)},
		"asr model speech":           {arkModel(arkplan.ASRModel, "", OperationSpeech)},
		"image edit":                 {arkModel(arkplan.Model, "", OperationImageEdit)},
		"two operations":             {{Name: "doubao-seed-2.1-pro", Operations: []ModelOperation{OperationChat, OperationEmbeddings}}},
		"no operation":               {{Name: "doubao-seed-2.1-pro"}},
		"legacy image flag":          {{Name: arkplan.Model, Image: true}},
		"unknown model":              {arkModel("gpt-5", "", OperationChat)},
	} {
		if err := arkPlanEntry(models...).validateOperations(); err == nil {
			t.Errorf("%s: invalid Agent Plan rows were accepted", name)
		} else if !strings.Contains(err.Error(), "unsupported operation") && !strings.Contains(err.Error(), "exactly one operation") {
			t.Errorf("%s: error %q does not name the rule", name, err)
		}
	}
	entry := arkPlanEntry(arkModel(arkplan.Model, "", OperationEmbeddings))
	err := entry.validateOperations()
	if err == nil || !strings.Contains(err.Error(), arkplan.Model) || !strings.Contains(err.Error(), string(OperationEmbeddings)) {
		t.Fatalf("the rejection must name the model and operation: %v", err)
	}
}

func TestArkRejectsDuplicatePublicModelOperations(t *testing.T) {
	entry := arkPlanEntry(arkModel("doubao-seed-2.1-pro", "same", OperationChat), arkModel("kimi-k3", "same", OperationChat))
	if err := entry.validateOperations(); err == nil || !strings.Contains(err.Error(), "same") {
		t.Fatalf("duplicate alias rows were accepted or misreported: %v", err)
	}
	entry = arkPlanEntry(arkModel("doubao-seed-2.1-pro", "seed", OperationChat), arkModel("doubao-seed-2.1-pro", "seed", OperationChat))
	if err := entry.validateOperations(); err == nil {
		t.Fatal("an identical duplicate row was accepted")
	}
	entry = arkPlanEntry(arkModel("doubao-seed-2.1-pro", "", OperationChat), arkModel("kimi-k3", "doubao-seed-2.1-pro", OperationChat))
	if err := entry.validateOperations(); err == nil {
		t.Fatal("an alias colliding with another row's upstream model name was accepted")
	}
	entry = arkPlanEntry(arkModel("doubao-seed-2.1-pro", "seed", OperationChat), arkModel("kimi-k3", "seed", OperationChat))
	entry.Prefix = "team"
	if err := entry.validateOperations(); err == nil || !strings.Contains(err.Error(), "team-seed") {
		t.Fatalf("the duplicate report must name the prefixed public model: %v", err)
	}
	entry = arkPlanEntry(
		arkModel("doubao-seed-2.1-pro", "shared", OperationChat),
		arkModel(arkplan.Model, "shared", OperationImageGeneration),
		arkModel(arkplan.PlanEmbeddingModel, "shared", OperationEmbeddings),
		arkModel(arkplan.PlanEmbeddingModel, "shared", OperationMultimodalEmbeddings),
		arkModel("glm-5.4", "glm-5.4-fast", OperationChat),
		arkModel("glm-5.3", "", OperationChat),
	)
	if err := entry.validateOperations(); err != nil {
		t.Fatalf("distinct operations or public names were treated as duplicates: %v", err)
	}
}

func TestNonArkCompatibilityOperationsUnchanged(t *testing.T) {
	entry := OpenAICompatibility{Name: "compat", BaseURL: "https://example.test/v1", Models: []OpenAICompatibilityModel{
		{Name: "chat", Operations: []ModelOperation{OperationChat, OperationImageGeneration, OperationImageEdit}},
		{Name: "image", Image: true},
		{Name: "plain"},
	}}
	if err := entry.validateOperations(); err != nil {
		t.Fatalf("ordinary compatibility rows were rejected: %v", err)
	}
	for name, models := range map[string][]OpenAICompatibilityModel{
		"video without Ark":  {{Name: "video", Operations: []ModelOperation{OperationVideoGeneration}}},
		"speech without Ark": {{Name: "voice", Operations: []ModelOperation{OperationSpeech}}},
		"embeddings row":     {{Name: "vector", Operations: []ModelOperation{OperationEmbeddings}}},
	} {
		entry.Models = models
		if err := entry.validateOperations(); err == nil {
			t.Errorf("%s: unsupported operation was accepted", name)
		}
	}
}
