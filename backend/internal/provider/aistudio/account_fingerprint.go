package aistudio

import "path/filepath"

// AccountFingerprint 返回账户固定指纹配置，不存在时按当前版本生成并保存。
// 指纹文件落在 WorkDir（或 storage state 所在目录）的 camoufox-fingerprint.json。
func AccountFingerprint(options Options) (map[string]any, error) {
	base := options.StorageStatePath
	if options.WorkDir != "" {
		base = filepath.Join(options.WorkDir, "state.json")
	}
	return loadAccountCamoufoxConfig(base, camoufoxFirefoxMajor, options.Locale, options.Timezone)
}
