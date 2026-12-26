package web

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// maxImageBytes bounds the multipart body of an avatar or playlist cover
// upload. The SPA downscales before uploading, so a real file is far smaller;
// the limit also bounds multipart parsing work.
const maxImageBytes = 4 << 20

// saveJPEGPart reads the single JPEG file named field from a multipart body and
// stores it at target atomically. noun names the image in the Chinese error
// messages ("头像", "封面"). It returns a zero status when the file was written;
// otherwise the status and message the caller should report.
func saveJPEGPart(w http.ResponseWriter, r *http.Request, field, target, noun string) (int, string) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImageBytes)
	if err := r.ParseMultipartForm(maxImageBytes); err != nil {
		return http.StatusBadRequest, noun + "文件过大"
	}
	file, _, err := r.FormFile(field)
	if err != nil {
		return http.StatusBadRequest, "缺少" + noun + "文件"
	}
	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxImageBytes+1))
	if err != nil {
		return http.StatusBadRequest, "读取" + noun + "失败"
	}
	if len(data) < 3 || len(data) > maxImageBytes ||
		data[0] != 0xff || data[1] != 0xd8 || data[2] != 0xff {
		return http.StatusBadRequest, noun + "必须是 JPEG"
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return http.StatusInternalServerError, "无法创建" + noun + "目录"
	}
	tmp, err := os.CreateTemp(dir, ".upload-*")
	if err != nil {
		return http.StatusInternalServerError, "无法保存" + noun
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return http.StatusInternalServerError, "无法保存" + noun
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return http.StatusInternalServerError, "无法保存" + noun
	}
	_ = os.Chmod(tmpName, 0o644)
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return http.StatusInternalServerError, "无法保存" + noun
	}
	return 0, ""
}
