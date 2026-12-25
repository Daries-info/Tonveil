package api

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/Daries-info/Tonveil/pkg/storage"
)

func (s *Server) toImportFolder(c echo.Context, f storage.ImportFolder) ImportFolder {
	categories := f.CategoryIDs
	if categories == nil {
		categories = []uuid.UUID{}
	}
	result := ImportFolder{
		Id:          f.ID,
		Name:        f.Name,
		Path:        f.Path,
		Type:        MediaType(f.Type),
		CategoryIds: categories,
		Available:   s.library.ImportFolderAvailable(c.Request().Context(), f),
		Importing:   s.library.Importing(),
		LastRunAt:   nullableOf(utc(f.LastRunAt)),
	}
	if f.LastResult != nil {
		result.LastResult = &f.LastResult
	}
	return result
}

func (s *Server) ListImportFolders(c echo.Context) error {
	folders, err := s.store.ListImportFolders(c.Request().Context())
	if err != nil {
		return err
	}
	items := make([]ImportFolder, 0, len(folders))
	for _, f := range folders {
		items = append(items, s.toImportFolder(c, f))
	}
	return c.JSON(http.StatusOK, map[string]any{"items": items})
}

func (s *Server) CreateImportFolder(c echo.Context) error {
	req, err := decode[ImportFolderCreate](c)
	if err != nil {
		return err
	}
	name, err := notBlank(req.Name)
	if err != nil {
		return err
	}
	folder := storage.ImportFolder{
		ID:          uuid.New(),
		Name:        name,
		Path:        req.Path,
		Type:        storage.TypeMusic,
		CategoryIDs: valueOr(req.CategoryIds, nil),
	}
	if req.Type != nil {
		folder.Type = string(*req.Type)
	}
	// Two folders must not be checked for overlap at the same time.
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	locations, err := s.store.ListLocations(ctx)
	if err != nil {
		return err
	}
	others, err := s.store.ListImportFolders(ctx)
	if err != nil {
		return err
	}
	if folder, err = s.library.PrepareImportFolder(ctx, folder, locations, others); err != nil {
		return err
	}
	var created storage.ImportFolder
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		if created, err = q.CreateImportFolder(ctx, folder); err != nil {
			return err
		}
		return audit(ctx, q, c, "import_folder.create", "import_folder", created.ID.String(),
			map[string]any{"after": created})
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, s.toImportFolder(c, created))
}

func (s *Server) UpdateImportFolder(c echo.Context, folderID FolderId) error {
	req, err := decode[ImportFolderUpdate](c)
	if err != nil {
		return err
	}
	if req.Name != nil {
		name, err := notBlank(*req.Name)
		if err != nil {
			return err
		}
		req.Name = &name
	}
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	old, err := s.store.GetImportFolder(ctx, folderID)
	if err != nil {
		return err
	}
	release, err := s.claim(folderID)
	if err != nil {
		return err
	}
	defer release()

	next := old
	next.Name = valueOr(req.Name, old.Name)
	next.Path = valueOr(req.Path, old.Path)
	next.CategoryIDs = valueOr(req.CategoryIds, old.CategoryIDs)
	if req.Type != nil {
		next.Type = string(*req.Type)
	}
	if next.Path != old.Path {
		locations, err := s.store.ListLocations(ctx)
		if err != nil {
			return err
		}
		others, err := s.store.ListImportFolders(ctx)
		if err != nil {
			return err
		}
		if next, err = s.library.PrepareImportFolder(ctx, next, locations, others); err != nil {
			return err
		}
	}
	var updated storage.ImportFolder
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		var err error
		if updated, err = q.UpdateImportFolder(ctx, next); err != nil {
			return err
		}
		changes := diff(old, updated)
		if len(changes) == 0 {
			return nil
		}
		return audit(ctx, q, c, "import_folder.update", "import_folder", folderID.String(), changes)
	})
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, s.toImportFolder(c, updated))
}

func (s *Server) DeleteImportFolder(c echo.Context, folderID FolderId) error {
	s.configMu.Lock()
	defer s.configMu.Unlock()

	ctx := c.Request().Context()
	old, err := s.store.GetImportFolder(ctx, folderID)
	if err != nil {
		return err
	}
	release, err := s.claim(folderID)
	if err != nil {
		return err
	}
	defer release()
	err = s.store.InTx(ctx, func(q storage.Queries) error {
		if err := q.DeleteImportFolder(ctx, folderID); err != nil {
			return err
		}
		return audit(ctx, q, c, "import_folder.delete", "import_folder", folderID.String(),
			map[string]any{"before": old})
	})
	if err != nil {
		return err
	}
	return c.NoContent(http.StatusNoContent)
}

func (s *Server) RunImport(c echo.Context) error {
	s.library.RunImport()
	commit, cancel := committing(c)
	defer cancel()
	err := s.store.InTx(commit, func(q storage.Queries) error {
		return audit(commit, q, c, "import_folder.run", "import_folder", "", nil)
	})
	if err != nil {
		return err
	}
	return c.NoContent(http.StatusAccepted)
}
