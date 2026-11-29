package controllers

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// english reads the Tenancy catalogue so builder tests see real labels.
func english() Text {
	raw, err := os.ReadFile("../../resources/lang/en.json")
	if err != nil {
		panic(err)
	}
	messages := map[string]string{}
	if err := json.Unmarshal(raw, &messages); err != nil {
		panic(err)
	}
	return func(key string, params map[string]any) string {
		text, ok := messages[key]
		if !ok {
			return "tenancy." + key
		}
		for name, value := range params {
			text = strings.ReplaceAll(text, "{"+name+"}", fmt.Sprint(value))
		}
		return text
	}
}
