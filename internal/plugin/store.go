package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/store"
)

const settingKey = "plugins.v1"

// LoadConfigs reads the installed plugin configurations from the settings
// table. A missing key is not an error.
func LoadConfigs(ctx context.Context, st *store.Store) ([]Config, error) {
	if st == nil {
		return nil, nil
	}
	raw, ok, err := st.Setting(ctx, settingKey)
	if err != nil || !ok || strings.TrimSpace(raw) == "" {
		return nil, err
	}
	var out []Config
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func SaveConfigs(ctx context.Context, st *store.Store, configs []Config) error {
	if st == nil {
		return errors.New("no store")
	}
	data, err := json.Marshal(configs)
	if err != nil {
		return err
	}
	return st.SetSetting(ctx, settingKey, string(data))
}

func openMultipartFile(path string) (*os.File, error) {
	return os.Open(path)
}
