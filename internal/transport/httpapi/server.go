package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"metrofind/internal/domain"
	"metrofind/internal/metro"
	"metrofind/internal/repository"
	"metrofind/internal/search"
)

type Server struct {
	repo      *repository.Postgres
	search    *search.Service
	graph     *metro.Graph
	logger    *log.Logger
	staticDir string
}

func New(repo *repository.Postgres, searchService *search.Service, graph *metro.Graph, staticDir string, logger *log.Logger) *Server {
	return &Server{repo: repo, search: searchService, graph: graph, staticDir: staticDir, logger: logger}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/stations", s.handleStations)
	mux.HandleFunc("POST /api/search", s.handleSearch)
	mux.HandleFunc("GET /api/requests/{id}", s.handlePublicRequestStatus)

	mux.HandleFunc("GET /api/admin/items", s.handleAdminItems)
	mux.HandleFunc("GET /api/admin/items/{id}", s.handleAdminItemByID)
	mux.HandleFunc("POST /api/admin/items", s.handleAdminCreateItem)
	mux.HandleFunc("PATCH /api/admin/items/{id}", s.handleAdminUpdateItem)
	mux.HandleFunc("GET /api/admin/requests", s.handleAdminRequests)
	mux.HandleFunc("GET /api/admin/requests/{id}", s.handleAdminRequestByID)
	mux.HandleFunc("PATCH /api/admin/requests/{id}", s.handleAdminUpdateRequest)
	mux.HandleFunc("GET /operator", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/operator.html", http.StatusFound) })
	mux.Handle("/", s.staticHandler())

	return s.withMiddleware(mux)
}

func (s *Server) staticHandler() http.Handler {
	if _, err := os.Stat(filepath.Join(s.staticDir, "index.html")); err != nil {
		s.logger.Printf("static files unavailable at %q: %v", s.staticDir, err)
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "web files are not available", http.StatusInternalServerError)
		})
	}
	return http.FileServer(http.Dir(s.staticDir))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.repo.Ping(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "база данных недоступна")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "database": "postgresql", "mode": "demo"})
}

func (s *Server) handleStations(w http.ResponseWriter, _ *http.Request) {

	writeJSON(w, http.StatusOK, map[string]any{"stations": s.graph.Stations()})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	var req domain.SearchRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.search.ValidateRequest(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	canonicalStation, ok := s.graph.CanonicalName(req.Station)
	if !ok {
		writeError(w, http.StatusBadRequest, "выберите станцию из списка")
		return
	}
	req.Station = canonicalStation

	nearbyStations, err := s.graph.NearbyStations(req.Station, 2)
	if err != nil {
		s.logger.Printf("resolve nearby stations: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось подготовить поиск")
		return
	}
	candidates, err := s.repo.FindCandidates(r.Context(), nearbyStations, req.LostDate)
	if err != nil {
		s.logger.Printf("find candidates: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось выполнить поиск")
		return
	}
	results := s.search.Rank(req, candidates)
	requestID, err := s.repo.CreateLostRequest(r.Context(), req, results)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "станция не найдена")
		return
	}
	if err != nil {
		s.logger.Printf("store request: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось зарегистрировать заявку")
		return
	}

	found := len(results) > 0
	message := "Подходящих вещей пока не найдено. Заявка зарегистрирована: оператор проверит новые поступления и свяжется с вами по дальнейшему сценарию."
	if found {
		message = "В базе есть вещи, которые могут соответствовать заявке. Она зарегистрирована и передана оператору для проверки."
	}
	// Candidate details are intentionally hidden from the public user.
	writeJSON(w, http.StatusOK, domain.SearchResponse{RequestID: requestID, Found: found, Message: message})
}

func (s *Server) handlePublicRequestStatus(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if !validRequestID(requestID) {
		writeError(w, http.StatusBadRequest, "номер заявки должен содержать от 5 до 10 цифр")
		return
	}
	status, err := s.repo.PublicRequestStatus(r.Context(), requestID)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "заявка с таким ID не найдена")
		return
	}
	if err != nil {
		s.logger.Printf("get public request status: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось получить статус заявки")
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) handleAdminItems(w http.ResponseWriter, r *http.Request) {
	items, err := s.repo.ListFoundItems(r.Context(), 200)
	if err != nil {
		s.logger.Printf("list admin items: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось загрузить найденные вещи")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAdminItemByID(w http.ResponseWriter, r *http.Request) {
	id, err := parseFoundItemID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "ID вещи должен быть положительным числом")
		return
	}
	item, err := s.repo.FindFoundItemByID(r.Context(), id)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "вещь с таким ID не найдена")
		return
	}
	if err != nil {
		s.logger.Printf("find admin item by id: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось найти вещь")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleAdminCreateItem(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateFoundItemRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateCreateItem(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	item, err := s.repo.CreateFoundItem(r.Context(), req)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusBadRequest, "выберите станцию из списка")
		return
	}
	if err != nil {
		s.logger.Printf("create found item: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось добавить найденную вещь")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": item})
}

func (s *Server) handleAdminUpdateItem(w http.ResponseWriter, r *http.Request) {
	id, err := parseFoundItemID(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "ID вещи должен быть положительным числом")
		return
	}
	var req domain.UpdateItemStatusRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !validItemStatus(req.Status) {
		writeError(w, http.StatusBadRequest, "допустимые статусы: stored, claimed, returned, archived")
		return
	}
	item, err := s.repo.UpdateFoundItemStatus(r.Context(), id, req.Status)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "вещь не найдена")
		return
	}
	if err != nil {
		s.logger.Printf("update item: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось обновить статус вещи")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleAdminRequests(w http.ResponseWriter, r *http.Request) {
	requests, err := s.repo.ListRecentRequests(r.Context(), 100)
	if err != nil {
		s.logger.Printf("list admin requests: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось загрузить заявки")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": requests})
}

func (s *Server) handleAdminRequestByID(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if !validRequestID(requestID) {
		writeError(w, http.StatusBadRequest, "номер заявки должен содержать от 5 до 10 цифр")
		return
	}
	requests, err := s.repo.FindRequestByID(r.Context(), requestID)
	if err != nil {
		s.logger.Printf("find admin request by id: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось найти заявку")
		return
	}
	if len(requests) == 0 {
		writeError(w, http.StatusNotFound, "заявка с таким ID не найдена")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": requests})
}

func (s *Server) handleAdminUpdateRequest(w http.ResponseWriter, r *http.Request) {
	requestID := strings.TrimSpace(r.PathValue("id"))
	if !validRequestID(requestID) {
		writeError(w, http.StatusBadRequest, "номер заявки должен содержать от 5 до 10 цифр")
		return
	}
	var req domain.UpdateLostRequestRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validateRequestResponse(req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.repo.UpdateLostRequest(r.Context(), requestID, req)
	if errors.Is(err, repository.ErrNotFound) {
		writeError(w, http.StatusNotFound, "заявка с таким ID не найдена")
		return
	}
	if err != nil {
		s.logger.Printf("update admin request: %v", err)
		writeError(w, http.StatusInternalServerError, "не удалось сохранить ответ оператора")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request": updated})
}

func validateCreateItem(req domain.CreateFoundItemRequest) error {
	if _, err := time.Parse("2006-01-02", req.FoundDate); err != nil {
		return errors.New("дата должна быть в формате YYYY-MM-DD")
	}
	for field, value := range map[string]string{
		"станция": req.Station, "место нахождения": req.Location, "категория": req.Category,
		"цвет": req.Color, "описание": req.Description,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("заполните поле: %s", field)
		}
	}
	if len([]rune(req.Description)) > 1500 {
		return errors.New("описание не должно превышать 1500 символов")
	}
	if len(req.Keywords) > 20 {
		return errors.New("не более 20 ключевых слов")
	}
	return nil
}

func validateRequestResponse(req domain.UpdateLostRequestRequest) error {
	if !validRequestStatus(req.Status) {
		return errors.New("допустимые статусы заявки: new, matched, reviewed, closed")
	}
	response := strings.TrimSpace(req.OperatorResponse)
	if response == "" {
		return errors.New("введите ответ пользователю")
	}
	if len([]rune(response)) > 2000 {
		return errors.New("ответ оператора не должен превышать 2000 символов")
	}
	return nil
}

func validRequestStatus(value string) bool {
	switch value {
	case "new", "matched", "reviewed", "closed":
		return true
	default:
		return false
	}
}

func parseFoundItemID(value string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid found item ID")
	}
	return id, nil
}

func validItemStatus(value string) bool {
	switch value {
	case "stored", "claimed", "returned", "archived":
		return true
	default:
		return false
	}
}

func validRequestID(value string) bool {
	if len(value) < 5 || len(value) > 10 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("тело запроса не должно быть пустым")
		}
		return errors.New("некорректный JSON-запрос")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("в запросе должен быть один JSON-объект")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("write response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return recoverer(securityHeaders(requestLogger(s.logger, next)))
}

func requestLogger(logger *log.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		next.ServeHTTP(w, r)
		logger.Printf("method=%s path=%s duration=%s", r.Method, r.URL.Path, time.Since(started).Round(time.Millisecond))
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; script-src 'self'; img-src 'self' data:")
		next.ServeHTTP(w, r)
	})
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Printf("panic recovered: %v", recovered)
				writeError(w, http.StatusInternalServerError, "внутренняя ошибка сервера")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
