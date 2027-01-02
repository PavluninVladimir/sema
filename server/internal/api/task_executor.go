package api

import "sort"

func taskExecutorField(current string, executors map[string]string) Field {
	field := Field{
		Type: "picker", Name: "executor", Label: "Где выполнять", Value: current,
		Hint:    "Если выбран другой экземпляр, задача ждёт передачи и запуска на нём.",
		Options: []string{"auto"}, OptionLabels: []string{"Автоматически"},
	}
	var others []string
	for key := range executors {
		if key != "auto" && key != "local" && key != "server" {
			others = append(others, key)
		}
	}
	sort.Slice(others, func(i, j int) bool {
		if executors[others[i]] == executors[others[j]] {
			return others[i] < others[j]
		}
		return executors[others[i]] < executors[others[j]]
	})
	for _, key := range append([]string{"local", "server"}, others...) {
		if label := executors[key]; label != "" {
			field.Options = append(field.Options, key)
			field.OptionLabels = append(field.OptionLabels, label)
		}
	}
	if current != "auto" && executors[current] == "" {
		field.Options = append(field.Options, current)
		field.OptionLabels = append(field.OptionLabels, "Недоступное устройство")
	}
	return field
}

func (s *Server) taskExecutorState(id string) (label string, canRun bool) {
	st := s.eng.Store()
	route, err := st.SourceRoute("task", id)
	if err != nil {
		return "Назначение недоступно", false
	}
	switch route.Executor {
	case "auto":
		return "Автоматически", true
	case "local":
		return "Этот экземпляр Сёмы", true
	case "server":
		label = "Серверный Сёма"
	default:
		executors, err := st.SourceExecutors()
		if err != nil || executors[route.Executor] == "" {
			return "Недоступное устройство", false
		}
		label = executors[route.Executor]
	}
	canRun, err = st.CanRunSource("task", id)
	return label, err == nil && canRun
}
