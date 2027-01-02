package managedcode

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"slices"
)

// ReadLocal читает подтверждённую копию выбранного репозитория по исходному
// идентификатору его привязки. Имя файла ищется в описи, а пустое имя — граф.
func (s *Store) ReadLocal(root, name string) ([]byte, error) {
	m, err := s.Manifest()
	if err != nil {
		return nil, err
	}
	id := digest([]byte(root))
	for _, repo := range m.Repositories {
		if repo.ID != id {
			continue
		}
		if name == "" {
			return s.readFile(repo.Graph)
		}
		i := slices.IndexFunc(repo.Files, func(file File) bool { return file.Path == name })
		if i >= 0 {
			return s.readFile(repo.Files[i])
		}
		break
	}
	return nil, os.ErrNotExist
}

func (s *Store) readFile(file File) ([]byte, error) {
	body := bytes.NewBuffer(make([]byte, 0, file.Size))
	for _, hash := range file.Chunks {
		block, err := s.ReadChunk(hash)
		if err != nil {
			return nil, err
		}
		body.Write(block)
	}
	return body.Bytes(), nil
}

func (s *Store) verifyGraph(repo Repository) error {
	body, err := s.readFile(repo.Graph)
	if err != nil {
		return err
	}
	var graph codeGraph
	if err := json.Unmarshal(body, &graph); err != nil {
		return err
	}
	if graph.Name != repo.Name || len(graph.Files) != len(repo.Files) || len(graph.Nodes) > maxGraphNodes {
		return errors.New("граф кода не соответствует описи")
	}
	names := make(map[string]bool, len(graph.Files))
	for i, file := range graph.Files {
		if file != repo.Files[i].Path {
			return errors.New("файл графа кода отсутствует в описи")
		}
		names[file] = true
	}
	for _, node := range graph.Nodes {
		if !names[node.File] || node.Line < 1 {
			return errors.New("некорректный узел графа кода")
		}
		for _, edge := range node.Out {
			if edge < 0 || edge >= len(graph.Nodes) {
				return errors.New("некорректная связь в графе кода")
			}
		}
	}
	return nil
}
