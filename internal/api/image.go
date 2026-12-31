package api

import (
	"context"
	"net/http"
	"strings"

	"hvcm/internal/backend"
	"hvcm/internal/service"
)

func (s *Server) imageList(w http.ResponseWriter, r *http.Request) {
	v, err := s.Svc.B.Images(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) imageFolderAdd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paths []string `json:"paths"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckImageFolders(in.Paths)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "add image folders "+strings.Join(in.Paths, ", "), func(ctx context.Context) error {
		return s.Svc.B.AddImageFolders(ctx, in.Paths)
	}, service.SecCSVs)
}

func (s *Server) imageFolderRemove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckImageFolder(in.Path)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "remove image folder from list "+in.Path, func(ctx context.Context) error {
		return s.Svc.B.RemoveImageFolder(ctx, in.Path)
	}, service.SecCSVs)
}

func (s *Server) imageUpdate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		Name string `json:"name"`
		OS   string `json:"os"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckImageUpdate(in.Path, in.Name, in.OS)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "update image "+in.Path+" (name "+in.Name+", os "+in.OS+")", func(ctx context.Context) error {
		return s.Svc.B.UpdateImage(ctx, in.Path, in.Name, in.OS)
	}, service.SecCSVs)
}

func (s *Server) imageDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckImagePath(in.Path)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "delete image "+in.Path, func(ctx context.Context) error {
		return s.Svc.B.DeleteImage(ctx, in.Path)
	}, service.SecCSVs)
}
func (s *Server) isoList(w http.ResponseWriter, r *http.Request) {
	v, err := s.Svc.B.ISOs(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) isoFolderAdd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paths []string `json:"paths"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckImageFolders(in.Paths)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "add ISO folders "+strings.Join(in.Paths, ", "), func(ctx context.Context) error {
		return s.Svc.B.AddISOFolders(ctx, in.Paths)
	}, service.SecCSVs)
}

func (s *Server) isoFolderRemove(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckImageFolder(in.Path)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "remove ISO folder from list "+in.Path, func(ctx context.Context) error {
		return s.Svc.B.RemoveISOFolder(ctx, in.Path)
	}, service.SecCSVs)
}

func (s *Server) isoRename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckISORename(in.Path, in.Name)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "rename ISO "+in.Path+" -> "+in.Name, func(ctx context.Context) error {
		return s.Svc.B.RenameISO(ctx, in.Path, in.Name)
	}, service.SecCSVs)
}

func (s *Server) isoDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path string `json:"path"`
	}
	err := decode(r, &in)
	if err == nil {
		err = backend.CheckISOPath(in.Path)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	s.submitSecs(w, r, "delete ISO "+in.Path, func(ctx context.Context) error {
		return s.Svc.B.DeleteISO(ctx, in.Path)
	}, service.SecCSVs)
}

func (s *Server) vmImage(w http.ResponseWriter, r *http.Request) {
	var spec backend.ImageSpec
	if err := decode(r, &spec); err != nil {
		writeErr(w, err)
		return
	}
	if err := spec.Validate(); err != nil {
		writeErr(w, err)
		return
	}
	id := r.PathValue("id")
	hint := s.vmHint(r)
	s.submitSecs(w, r, "make image "+spec.Name+" from "+hint.Name, func(ctx context.Context) error {
		return s.Svc.B.CreateImage(backend.WithVMHint(ctx, hint), id, spec)
	}, vmSections...)
}
