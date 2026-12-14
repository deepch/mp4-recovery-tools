// Package report is the repair result and the closed set of error and warning codes.
package report

import "fmt"

// Refusal codes. The output file is not published when Run returns one of these.
const (
	ErrNotMP4       = "not_mp4"
	ErrNothingKept  = "nothing_kept"
	ErrEncrypted    = "encrypted"
	ErrInconsistent = "inconsistent_output"
	ErrTooLarge     = "file_too_large"
	ErrCanceled     = "canceled"
)

// Warning codes for v1. A new code is added in the same change that emits it.
const (
	WarnMoovMissing             = "moov_missing"
	WarnMoovTruncated           = "moov_truncated"
	WarnBadBoxSize              = "bad_box_size"
	WarnResync                  = "resync"
	WarnBoxTooDeep              = "box_too_deep"
	WarnSampleOutOfRange        = "sample_out_of_range"
	WarnSampleTableInconsistent = "sample_table_inconsistent"
	WarnTruncatedMdat           = "truncated_mdat"
	WarnParamSetsMissing        = "param_sets_missing"
	WarnNoKeyframe              = "no_keyframe"
	WarnAccessUnitSplit         = "access_unit_split"
	WarnDurationEstimated       = "duration_estimated"
	WarnFragmentedFlattened     = "fragmented_flattened"
	WarnFragmentTruncated       = "fragment_truncated"
	WarnEncrypted               = "encrypted"
	WarnCodecUnsupported        = "codec_unsupported"
	WarnAACConfigMissing        = "aac_config_missing"
	WarnAACConfigChanged        = "aac_config_changed"
	WarnExternalData            = "external_data"
	WarnBrandMissing            = "brand_missing"
	WarnBrandTruncated          = "brand_truncated"
	WarnBrandSubstituted        = "brand_substituted"
	WarnMoovDuplicate           = "moov_duplicate"
	WarnSttsBad                 = "stts_bad"
	WarnFreeSkip                = "free_skip"
	WarnTailExtra               = "tail_extra"
	WarnAVCCBuilt               = "avcc_built"
	WarnBoxSizeWrong            = "box_size_wrong"
	WarnBoxSizeZero             = "box_size_zero"
	WarnCttsBad                 = "ctts_bad"
	WarnStscBad                 = "stsc_bad"
	WarnStssBad                 = "stss_bad"
	WarnStszBad                 = "stsz_bad"
	WarnDurationMismatch        = "duration_mismatch"
	WarnUUID                    = "uuid"
	WarnUnknownBox              = "unknown_box"
	WarnTrackRemoved            = "track_removed"
	WarnEditList                = "edit_list"
	WarnHVCCBuilt               = "hvcc_built"
	WarnMFRAAbsent              = "mfra_absent"
)

// CodeError is the engine error. Callers show Code, not a free-form contract.
type CodeError struct {
	Code string
	Err  error
}

func (e *CodeError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err == nil {
		return e.Code
	}
	return e.Code + ": " + e.Err.Error()
}

func (e *CodeError) Unwrap() error { return e.Err }

// Errorf builds a CodeError with an English message for logs.
func Errorf(code, format string, args ...any) *CodeError {
	return &CodeError{Code: code, Err: fmt.Errorf(format, args...)}
}

// Report is the public JSON result of a repair.
type Report struct {
	InputBytes         int64         `json:"input_bytes"`
	OutputBytes        int64         `json:"output_bytes"`
	BytesKept          int64         `json:"bytes_kept"`
	DurationEstimateMs int64         `json:"duration_estimate_ms"`
	DurationEstimated  bool          `json:"duration_estimated"`
	Truncated          bool          `json:"truncated"`
	Tracks             []TrackReport `json:"tracks"`
	Warnings           []Warning     `json:"warnings"`
}

// TrackReport describes one track in the output file.
type TrackReport struct {
	ID             int    `json:"id"`
	Kind           string `json:"kind"`
	Codec          string `json:"codec"`
	SamplesKept    int    `json:"samples_kept"`
	SamplesDropped int    `json:"samples_dropped"`
	Timescale      int    `json:"timescale"`
	DurationMs     int64  `json:"duration_ms"`
}

// Warning is one entry in the closed code list.
type Warning struct {
	Code   string `json:"code"`
	Offset int64  `json:"offset,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// Has reports whether a warning code is present.
func Has(ws []Warning, code string) bool {
	for _, w := range ws {
		if w.Code == code {
			return true
		}
	}
	return false
}
