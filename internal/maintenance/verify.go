// Package maintenance verifies a quiescent installation or restored backup.
package maintenance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"cotests/internal/artifact"
	"cotests/internal/db"
	"gorm.io/gorm"
)

type Report struct {
	Artifacts   int64 `json:"artifacts"`
	Bytes       int64 `json:"bytes"`
	Submissions int64 `json:"submissions"`
	Revisions   int64 `json:"revisions"`
	Tests       int64 `json:"tests"`
}

// Verify reads exact retained bytes; it never schedules evaluations or repairs
// missing data. Run with writers stopped so DB and artifact files form one copy.
func Verify(ctx context.Context, database *gorm.DB, store artifact.Store) (Report, error) {
	var report Report
	var last uint
	for {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		var items []db.Artifact
		if err := database.WithContext(ctx).Where("id > ?", last).Order("id").Limit(200).Find(&items).Error; err != nil {
			return report, err
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			file, err := store.Open(&item)
			if err != nil {
				return report, fmt.Errorf("artifact %d: %w", item.ID, err)
			}
			hash := sha256.New()
			size, copyErr := io.Copy(hash, file)
			closeErr := file.Close()
			if copyErr != nil {
				return report, copyErr
			}
			if closeErr != nil {
				return report, closeErr
			}
			if size != item.SizeBytes || hex.EncodeToString(hash.Sum(nil)) != item.SHA256 {
				return report, fmt.Errorf("artifact %d: size or SHA-256 mismatch", item.ID)
			}
			report.Artifacts++
			report.Bytes += size
			last = item.ID
		}
	}
	for _, counter := range []struct {
		model any
		dest  *int64
	}{{&db.Submission{}, &report.Submissions}, {&db.ProblemRevision{}, &report.Revisions}, {&db.TestCase{}, &report.Tests}} {
		if err := database.WithContext(ctx).Model(counter.model).Count(counter.dest).Error; err != nil {
			return report, err
		}
	}
	return report, nil
}
