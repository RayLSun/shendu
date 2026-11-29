package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type BackupInfo struct {
	Path         string    `json:"path"`
	ManifestPath string    `json:"manifest_path"`
	CreatedAt    time.Time `json:"created_at"`
	Size         int64     `json:"size"`
	SHA256       string    `json:"sha256"`
}

type backupManifest struct {
	FormatVersion int       `json:"format_version"`
	CreatedAt     time.Time `json:"created_at"`
	DatabasePath  string    `json:"database_path"`
	Size          int64     `json:"size"`
	SHA256        string    `json:"sha256"`
}

// Backup creates a transactionally consistent SQLite snapshot using
// VACUUM INTO. It is safe to call while the local server is serving requests.
func (s *Store) Backup(ctx context.Context, directory string) (BackupInfo, error) {
	if s.path == "" || s.path == ":memory:" {
		return BackupInfo{}, errors.New("backup requires a file-backed database")
	}
	if strings.TrimSpace(directory) == "" {
		return BackupInfo{}, errors.New("backup directory is required")
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return BackupInfo{}, fmt.Errorf("create backup directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return BackupInfo{}, fmt.Errorf("secure backup directory: %w", err)
	}
	now := time.Now().UTC()
	name := "shendu-" + now.Format("20060102T150405.000000000Z") + ".db"
	databasePath := filepath.Join(directory, name)
	if _, err := os.Stat(databasePath); err == nil {
		return BackupInfo{}, fmt.Errorf("backup already exists: %s", databasePath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return BackupInfo{}, err
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO "+quoteSQLiteString(databasePath)); err != nil {
		return BackupInfo{}, fmt.Errorf("backup sqlite: %w", err)
	}
	if err := os.Chmod(databasePath, 0o600); err != nil {
		return BackupInfo{}, fmt.Errorf("secure backup: %w", err)
	}
	size, digest, err := fileSizeAndHash(databasePath)
	if err != nil {
		_ = os.Remove(databasePath)
		return BackupInfo{}, err
	}
	manifest := backupManifest{
		FormatVersion: 1,
		CreatedAt:     now,
		DatabasePath:  s.path,
		Size:          size,
		SHA256:        digest,
	}
	manifestPath := strings.TrimSuffix(databasePath, ".db") + ".json"
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = os.Remove(databasePath)
		return BackupInfo{}, err
	}
	data = append(data, '\n')
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		_ = os.Remove(databasePath)
		return BackupInfo{}, fmt.Errorf("write backup manifest: %w", err)
	}
	return BackupInfo{
		Path: databasePath, ManifestPath: manifestPath, CreatedAt: now,
		Size: size, SHA256: digest,
	}, nil
}

// PruneBackups retains the newest complete backup pairs and removes older
// database and manifest files. Partial or unrelated files are left untouched.
func PruneBackups(directory string, keep int) error {
	if keep < 1 {
		return errors.New("backup retention must be at least 1")
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	type backupPair struct {
		database string
		manifest string
	}
	var pairs []backupPair
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "shendu-") || !strings.HasSuffix(entry.Name(), ".db") {
			continue
		}
		manifest := strings.TrimSuffix(entry.Name(), ".db") + ".json"
		if _, _, err := verifyBackupPair(filepath.Join(directory, entry.Name())); err != nil {
			// A database and manifest with matching names are not enough.
			// Leave damaged or partial pairs untouched for manual recovery.
			continue
		}
		pairs = append(pairs, backupPair{database: entry.Name(), manifest: manifest})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].database > pairs[j].database })
	for _, pair := range pairs[minInt(keep, len(pairs)):] {
		_ = os.Remove(filepath.Join(directory, pair.database))
		_ = os.Remove(filepath.Join(directory, pair.manifest))
	}
	return nil
}

// RestoreDatabase replaces destination with a verified backup. A matching
// manifest written by Backup must be present next to the database snapshot.
// The caller must stop the serving process before invoking it.
func RestoreDatabase(source, destination string) error {
	source = strings.TrimSpace(source)
	destination = strings.TrimSpace(destination)
	if source == "" || destination == "" {
		return errors.New("source and destination are required")
	}
	sourceInfo, manifest, err := verifyBackupPair(source)
	if err != nil {
		return err
	}

	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	header := make([]byte, 16)
	if _, err := io.ReadFull(in, header); err != nil || string(header) != "SQLite format 3\x00" {
		return errors.New("backup source is not a SQLite database")
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".restore-*.db")
	if err != nil {
		return err
	}
	tempPath := temporary.Name()
	defer os.Remove(tempPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return err
	}
	tempHash := sha256.New()
	copied, err := io.Copy(io.MultiWriter(temporary, tempHash), in)
	if err != nil {
		temporary.Close()
		return fmt.Errorf("copy backup: %w", err)
	}
	if copied != sourceInfo.Size() ||
		!strings.EqualFold(hex.EncodeToString(tempHash.Sum(nil)), manifest.SHA256) {
		temporary.Close()
		return errors.New("copied backup changed while restoring")
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if err := replaceFile(tempPath, destination); err != nil {
		return fmt.Errorf("replace database: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		_ = os.Remove(destination + suffix)
	}
	return nil
}

// verifyBackupPair checks the manifest identity, file type, size, and SHA-256.
// It returns the verified database's file information to avoid a second stat
// between validation and use.
func verifyBackupPair(databasePath string) (os.FileInfo, backupManifest, error) {
	databasePath = strings.TrimSpace(databasePath)
	if databasePath == "" {
		return nil, backupManifest{}, errors.New("backup source is required")
	}
	info, err := os.Lstat(databasePath)
	if err != nil {
		return nil, backupManifest{}, fmt.Errorf("stat backup: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, backupManifest{}, errors.New("backup source must be a regular file")
	}
	manifestPath := strings.TrimSuffix(databasePath, filepath.Ext(databasePath)) + ".json"
	manifestInfo, err := os.Lstat(manifestPath)
	if err != nil {
		return nil, backupManifest{}, fmt.Errorf("stat backup manifest: %w", err)
	}
	if !manifestInfo.Mode().IsRegular() {
		return nil, backupManifest{}, errors.New("backup manifest must be a regular file")
	}
	if manifestInfo.Size() > 1<<20 {
		return nil, backupManifest{}, errors.New("backup manifest is unexpectedly large")
	}
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return nil, backupManifest{}, fmt.Errorf("read backup manifest: %w", err)
	}
	var manifest backupManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, backupManifest{}, fmt.Errorf("parse backup manifest: %w", err)
	}
	if manifest.FormatVersion != 1 {
		return nil, backupManifest{}, fmt.Errorf("unsupported backup manifest version %d", manifest.FormatVersion)
	}
	if manifest.Size != info.Size() {
		return nil, backupManifest{}, errors.New("backup size does not match manifest")
	}
	if len(manifest.SHA256) != sha256.Size*2 {
		return nil, backupManifest{}, errors.New("backup manifest has an invalid sha256")
	}
	if _, err := hex.DecodeString(manifest.SHA256); err != nil {
		return nil, backupManifest{}, fmt.Errorf("backup manifest has an invalid sha256: %w", err)
	}
	size, digest, err := fileSizeAndHash(databasePath)
	if err != nil {
		return nil, backupManifest{}, fmt.Errorf("hash backup: %w", err)
	}
	if size != manifest.Size || !strings.EqualFold(digest, manifest.SHA256) {
		return nil, backupManifest{}, errors.New("backup content does not match manifest")
	}
	return info, manifest, nil
}

// replaceFile handles the Windows restriction that os.Rename cannot replace an
// existing file, while preserving the old database if the final rename fails.
func replaceFile(source, destination string) error {
	if _, err := os.Stat(destination); errors.Is(err, os.ErrNotExist) {
		return os.Rename(source, destination)
	} else if err != nil {
		return err
	}
	backup := destination + ".restore-old"
	_ = os.Remove(backup)
	if err := os.Rename(destination, backup); err != nil {
		return err
	}
	if err := os.Rename(source, destination); err != nil {
		_ = os.Rename(backup, destination)
		return err
	}
	_ = os.Remove(backup)
	return nil
}

func quoteSQLiteString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func fileSizeAndHash(path string) (int64, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer file.Close()
	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return 0, "", err
	}
	return size, hex.EncodeToString(hash.Sum(nil)), nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
