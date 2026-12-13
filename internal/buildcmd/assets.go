package buildcmd

import (
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func readAsset(srcRoot, ref string) ([]byte, string, error) {
	cleanRef := strings.TrimPrefix(ref, "/")
	fullPath := filepath.Clean(filepath.Join(srcRoot, filepath.FromSlash(cleanRef)))
	if !strings.HasPrefix(fullPath, filepath.Clean(srcRoot)+string(filepath.Separator)) && fullPath != filepath.Clean(srcRoot) {
		return nil, "", fmt.Errorf("asset path escapes source root: %s", ref)
	}
	realPath, err := filepath.EvalSymlinks(fullPath)
	if err != nil {
		return nil, "", fmt.Errorf("resolving asset path %s: %w", ref, err)
	}
	realRoot, err := filepath.EvalSymlinks(filepath.Clean(srcRoot))
	if err != nil {
		return nil, "", fmt.Errorf("resolving source root: %w", err)
	}
	if !strings.HasPrefix(realPath, realRoot+string(filepath.Separator)) && realPath != realRoot {
		return nil, "", fmt.Errorf("asset path escapes source root via symlink: %s", ref)
	}
	content, err := os.ReadFile(realPath)
	if err != nil {
		return nil, "", fmt.Errorf("reading asset %s: %w", ref, err)
	}
	return content, cleanRef, nil
}

func assetToDataURL(srcRoot, ref string) (string, error) {
	content, p, err := readAsset(srcRoot, ref)
	if err != nil {
		return "", err
	}
	mimeType := detectMimeType(p, content)
	return "data:" + mimeType + ";base64," + encodeBase64(content), nil
}

func detectMimeType(p string, content []byte) string {
	ext := strings.ToLower(filepath.Ext(p))
	switch ext {
	case ".css":
		return mimeTextCSS
	case ".js":
		return "application/javascript"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".woff":
		return "font/woff"
	case extWoff2:
		return "font/woff2"
	case ".ttf":
		return "font/ttf"
	case ".ico":
		return "image/x-icon"
	default:
		return http.DetectContentType(content)
	}
}

func copyStaticAssets(srcRoot, dstRoot string, passthrough []string) error {
	// css, fonts, images, and js are written directly as fingerprinted copies by
	// writeHashedAssets; copying the originals would produce unreferenced dead files.
	// ld/ (JSON-LD structured data) and .well-known/ (e.g. security.txt) are served
	// verbatim and are not fingerprinted.
	//
	// manifest.json and site.webmanifest are NOT copied here even though they are
	// "well-known" files: unlike the files below, their icons[].src entries name
	// other local assets, which must stay in sync with those assets' fingerprinted
	// filenames. writeManifestFiles (called from writePages, once basePath and the
	// page-fingerprinting pass are available) rewrites and writes them instead.
	dirs := []string{"ld", wellKnownDir}
	files := []string{"favicon.ico", "robots.txt", sitemapXML, "llms.txt", "humans.txt"}

	extraDirs, extraFiles, err := classifyPassthroughPaths(srcRoot, passthrough)
	if err != nil {
		return err
	}
	dirs = append(dirs, extraDirs...)
	files = append(files, extraFiles...)

	if err := copyExistingDirs(srcRoot, dstRoot, dirs); err != nil {
		return err
	}
	return copyExistingFiles(srcRoot, dstRoot, files)
}

// classifyPassthroughPaths sorts -passthrough-files entries (relative to
// srcRoot) into the dirs/files buckets copyExistingDirs/copyExistingFiles
// expect, by stat'ing each one.
//
// A declared entry that does not exist is a hard error here, deliberately
// unlike the hardcoded well-known list (favicon.ico, robots.txt, ...) that
// copyExistingFiles/copyExistingDirs skip when absent: a site may legitimately
// ship none of those, whereas -passthrough-files is an explicit assertion that
// a path is present and must reach dist. Dropping a bad entry silently hid two
// failures at once — the file never landed in the output, and because
// internal/linkcheck trusts this same list by declaration rather than by a
// second disk check, an <a href> to it was exempted from the broken-link check
// too. A typo therefore shipped a dead link that no gate caught, which is the
// opposite of what both features exist for.
//
// Every missing entry is collected and reported together, so a site fixing
// several does not rediscover them one build at a time.
func classifyPassthroughPaths(srcRoot string, passthrough []string) (dirs, files []string, err error) {
	var missing []string
	for _, p := range passthrough {
		info, statErr := os.Stat(filepath.Join(srcRoot, p))
		if statErr != nil {
			if os.IsNotExist(statErr) {
				missing = append(missing, p)
				continue
			}
			return nil, nil, fmt.Errorf("stat -passthrough-files path %q: %w", p, statErr)
		}
		if info.IsDir() {
			dirs = append(dirs, p)
		} else {
			files = append(files, p)
		}
	}
	if len(missing) > 0 {
		return nil, nil, fmt.Errorf(
			"-passthrough-files: %d declared path(s) not found under the assets dir %s: %s",
			len(missing), srcRoot, strings.Join(missing, ", "))
	}
	return dirs, files, nil
}

// manifestFiles lists the JSON web-app-manifest files whose icons[].src entries
// must be rewritten to their content-fingerprinted paths — see writeManifestFiles.
var manifestFiles = []string{fileManifestJSON, fileSiteWebmanifest}

// writeManifestFiles reads each file in manifestFiles from srcRoot — a site may
// ship neither, one, or both, so a missing file is silently skipped exactly
// like copyExistingFiles does for the other well-known files — rewrites any
// icons[].src entries to their content-fingerprinted paths via
// fingerprintManifestIcons, and writes the result to dstRoot. Discovered
// hashedRelPath → originalRelPath copy instructions are merged into toCopy so
// the caller's single writeHashedAssets pass (shared with page-level HTML
// fingerprinting) copies the icon files too.
//
// Unlike copyExistingFiles, this never does a verbatim byte copy of a *present*
// file: even a manifest with no icons key is still re-written to dstRoot
// (unchanged), so its presence in dist keeps matching its presence in srcRoot
// exactly as copyExistingFiles would have produced.
func writeManifestFiles(srcRoot, dstRoot, basePath string, toCopy map[string]string, logger *slog.Logger) error {
	for _, file := range manifestFiles {
		src := filepath.Join(srcRoot, file)
		data, err := os.ReadFile(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}

		rewritten, err := fingerprintManifestIcons(data, srcRoot, basePath, file, toCopy, logger)
		if err != nil {
			return fmt.Errorf("fingerprinting icons in %s: %w", file, err)
		}

		dst := filepath.Join(dstRoot, file)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dst, rewritten, 0o644); err != nil { //nolint:gosec
			return fmt.Errorf(errFmtWriting, dst, err)
		}

		// A page's own <link rel="manifest" href="..."> is fingerprinted earlier,
		// during HTML rendering (fingerprintLocalAssets' manifestTagRE step),
		// which treats the manifest like any other opaque asset: it hashes
		// file's PRE-rewrite bytes and registers that hash in toCopy. It has to
		// run that early — basePath/siteData aren't known until then — which
		// means it always hashes the manifest before icons[].src has even been
		// touched. If toCopy still holds that stale entry, the caller's
		// writeHashedAssets pass would overwrite the hashed path with the
		// UNREWRITTEN bytes read straight back off disk, undoing the fix above
		// for the one file real pages actually link to and leaving only the
		// unreferenced bare-name copy correct. This shipped exactly that way in
		// ffreis-vanessa-sogari-infra's site.webmanifest: a correct
		// "/favicon.svg" → "/favicon.<hash>.svg" rewrite that never reached the
		// manifest a single page on the live site pointed at.
		//
		// Fix: claim the entry here instead — delete it (so writeHashedAssets
		// skips it) and write the REWRITTEN bytes under that same hashed name
		// ourselves. The written file is content-addressed by its pre-rewrite
		// bytes rather than its own, which is a minor address/content mismatch
		// against this build's own addressing convention, but correctness of
		// what's served matters more than that invariant for a file nothing
		// else looks up by hash.
		for hashedRel, origRel := range toCopy {
			if origRel != file {
				continue
			}
			delete(toCopy, hashedRel)
			hashedDst := filepath.Join(dstRoot, filepath.FromSlash(hashedRel))
			if err := os.MkdirAll(filepath.Dir(hashedDst), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(hashedDst, rewritten, 0o644); err != nil { //nolint:gosec
				return fmt.Errorf(errFmtWriting, hashedDst, err)
			}
		}
	}
	return nil
}

func copyExistingDirs(srcRoot, dstRoot string, dirs []string) error {
	for _, dir := range dirs {
		src := filepath.Join(srcRoot, dir)
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}

		dst := filepath.Join(dstRoot, dir)
		if err := copyDir(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func copyExistingFiles(srcRoot, dstRoot string, files []string) error {
	for _, file := range files {
		src := filepath.Join(srcRoot, file)
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}

		dst := filepath.Join(dstRoot, file)
		if err := copyFile(src, dst); err != nil {
			return err
		}
	}
	return nil
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)

		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}

		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}

	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}

	return out.Close()
}

// extensionFromContentType maps a MIME content-type to a file extension.
func extensionFromContentType(contentType string) string {
	trimmed := strings.TrimSpace(strings.Split(contentType, ";")[0])
	if trimmed == "" {
		return ""
	}
	if exts, err := mime.ExtensionsByType(trimmed); err == nil {
		for _, ext := range exts {
			normalized := normalizeExt(ext)
			if normalized != "" {
				return normalized
			}
		}
	}
	switch trimmed {
	case mimeTextCSS:
		return ".css"
	case "application/javascript", "text/javascript":
		return ".js"
	case "font/woff2":
		return extWoff2
	case "font/woff":
		return ".woff"
	case "font/ttf", "application/x-font-ttf":
		return ".ttf"
	case "image/svg+xml":
		return ".svg"
	case "image/x-icon":
		return ".ico"
	default:
		return ""
	}
}
