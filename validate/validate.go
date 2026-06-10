package validate

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	"emperror.dev/errors"
	"github.com/ocfl-archive/filesystem/pkg/writefs"
	"github.com/ocfl-archive/filesystem/pkg/zipfs"
	"github.com/ocfl-archive/gocfl/v3/pkg/ocfl"
	"github.com/ocfl-archive/gocfl/v3/pkg/ocfl/validation"
	"github.com/ocfl-archive/gocfl/v3/pkg/ocfllogger"
)

// OCFL validates an OCFL structure (storage root or object) at the given path within fsys.
// It writes log messages and results to the provided logger.
func OCFL(ctx context.Context, fsys fs.FS, path string, signature string, logger ocfllogger.OCFLLogger) (string, []*validation.Error, []*validation.Error, error) {
	logger.Info().Msgf("validating '%s'", path)

	var srFS fs.FS
	var objFS fs.FS
	var err error

	logger.ClearValidationErrors()

	isZip := strings.HasSuffix(strings.ToLower(path), ".zip")
	if isZip {
		zipFS, err := zipfs.NewFSFile(fsys, path, logger.Logger())
		if err != nil {
			return "", nil, nil, fmt.Errorf("cannot open zip filesystem for '%s': %v", path, err)
		}
		defer zipFS.Close()
		srFS = zipFS
	} else {
		if strings.HasPrefix(path, "vfs:/") {
			srFS, err = writefs.Sub(fsys, path)
			if err != nil {
				return "", nil, nil, fmt.Errorf("cannot get filesystem for '%s': %v", path, err)
			}
		} else if strings.HasPrefix(signature, "vfs:/") {
			objFS, err = writefs.Sub(fsys, signature)
			if err != nil {
				return "", nil, nil, fmt.Errorf("cannot get filesystem for '%s': %v", signature, err)
			}
		}
	}

	if srFS != nil {
		// Try loading as storage root first
		sr, err := ocfl.LoadStorageRoot(ctx, srFS, nil, nil, logger)
		if err != nil {
			return "", nil, nil, errors.Wrap(err, "cannot load ocfl storage root")
		} else {
			defer sr.Close()
			logger.Info().Msg("detected OCFL storage root, starting check...")
			if err := sr.Check(); err != nil {
				return "", nil, nil, fmt.Errorf("ocfl storage root not valid: %v", err)
			}
			logger.Info().Msg("ocfl storage root is valid")
			if !isZip {
				return "", nil, nil, nil
			}
			fis, err := fs.ReadDir(srFS, ".")
			if err != nil {
				return "", nil, nil, errors.Wrapf(err, "cannot read directory '%s'", path)
			}
			for _, fi := range fis {
				if !fi.IsDir() {
					continue
				}
				if fi.Name() == "extensions" {
					continue
				}
				objFS, err = fs.Sub(srFS, fi.Name())
				if err != nil {
					return "", nil, nil, errors.Wrapf(err, "cannot get sub filesystem for [%v]%s", srFS, fi.Name())
				}
				break
			}
			if objFS == nil && signature != "" {
				objPath, err := sr.IdToFolder(signature)
				if err != nil {
					return "", nil, nil, errors.Wrapf(err, "cannot get object path for signature '%s'", signature)
				}
				objFS, err = fs.Sub(srFS, objPath)
				if err != nil {
					return "", nil, nil, errors.Wrapf(err, "cannot get sub filesystem for [%v]%s", srFS, objPath)
				}
			}
		}
	}
	if objFS == nil {
		var validationErrors []*validation.Error
		var validationWarnings []*validation.Error
		for _, validationError := range logger.ValidationErrors() {
			if validationError.Code[0] == 'W' {
				validationWarnings = append(validationWarnings, validationError)
			} else {
				validationErrors = append(validationErrors, validationError)
			}
		}

		return "Storage Root", validationWarnings, validationErrors, nil
	}

	logger.Info().Msgf("loading object from '%v'", objFS)
	obj, err := ocfl.LoadObject(ctx, objFS, nil, logger)
	if err != nil {
		return "", nil, nil, fmt.Errorf("cannot load ocfl structure (neither storage root nor object): %v", err)
	}
	defer obj.Close()

	logger.Info().Msg("detected OCFL object, starting validation...")
	checker := obj.GetValidator()
	defer checker.Close()
	if err := checker.Validate(); err != nil {
		return "", nil, nil, fmt.Errorf("ocfl object not valid: %v", err)
	}

	var validationErrors []*validation.Error
	var validationWarnings []*validation.Error
	for _, validationError := range logger.ValidationErrors() {
		if validationError.Code[0] == 'W' {
			validationWarnings = append(validationWarnings, validationError)
		} else {
			validationErrors = append(validationErrors, validationError)
		}
	}
	if len(validationErrors) > 0 {
		logger.Error().Msg("ocfl object is not valid")
	} else {
		logger.Info().Msg("ocfl object is valid")
	}

	return obj.GetID(), validationWarnings, validationErrors, nil
}
