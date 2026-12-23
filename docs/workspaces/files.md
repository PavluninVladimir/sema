# Изменённые файлы рабочих пространств

Срез локальной работы 20 декабря 2026 года. Пути в первом разделе отсчитываются от sema, во втором от sema-desk-gpui, в третьем от sema-agent. Файлы временных профилей и сборок сюда не входят.

## Сервер, Web и документация

Ветка `test/workspace-inventory`. Всего файлов — 221.

### Код ядра и Web

- [server/cmd/sema/main.go](../../server/cmd/sema/main.go)
- [server/cmd/sema/workspace.go](../../server/cmd/sema/workspace.go)
- [server/internal/api/assign.go](../../server/internal/api/assign.go)
- [server/internal/api/executor.go](../../server/internal/api/executor.go)
- [server/internal/api/local_setup_chats.go](../../server/internal/api/local_setup_chats.go)
- [server/internal/api/server.go](../../server/internal/api/server.go)
- [server/internal/api/settings_agent.go](../../server/internal/api/settings_agent.go)
- [server/internal/api/settings_agents.go](../../server/internal/api/settings_agents.go)
- [server/internal/api/settings_draft.go](../../server/internal/api/settings_draft.go)
- [server/internal/api/settings_rare.go](../../server/internal/api/settings_rare.go)
- [server/internal/api/storages.go](../../server/internal/api/storages.go)
- [server/internal/api/ui.go](../../server/internal/api/ui.go)
- [server/internal/api/web.go](../../server/internal/api/web.go)
- [server/internal/api/workspace.go](../../server/internal/api/workspace.go)
- [server/internal/api/workspace_device.go](../../server/internal/api/workspace_device.go)
- [server/internal/api/workspace_models.go](../../server/internal/api/workspace_models.go)
- [server/internal/api/workspace_settings.go](../../server/internal/api/workspace_settings.go)
- [server/internal/auth/auth.go](../../server/internal/auth/auth.go)
- [server/internal/backup/workspace.go](../../server/internal/backup/workspace.go)
- [server/internal/config/config.go](../../server/internal/config/config.go)
- [server/internal/engine/agent_ask.go](../../server/internal/engine/agent_ask.go)
- [server/internal/engine/agent_link.go](../../server/internal/engine/agent_link.go)
- [server/internal/engine/agent_serve.go](../../server/internal/engine/agent_serve.go)
- [server/internal/engine/assign.go](../../server/internal/engine/assign.go)
- [server/internal/engine/engine.go](../../server/internal/engine/engine.go)
- [server/internal/engine/executor.go](../../server/internal/engine/executor.go)
- [server/internal/engine/managed.go](../../server/internal/engine/managed.go)
- [server/internal/engine/workspace_models.go](../../server/internal/engine/workspace_models.go)
- [server/internal/store/assignments.go](../../server/internal/store/assignments.go)
- [server/internal/store/auth.go](../../server/internal/store/auth.go)
- [server/internal/store/executor.go](../../server/internal/store/executor.go)
- [server/internal/store/executor_plan.go](../../server/internal/store/executor_plan.go)
- [server/internal/store/managed.go](../../server/internal/store/managed.go)
- [server/internal/store/setting_defs.go](../../server/internal/store/setting_defs.go)
- [server/internal/store/settings_draft.go](../../server/internal/store/settings_draft.go)
- [server/internal/store/settings_log.go](../../server/internal/store/settings_log.go)
- [server/internal/store/store.go](../../server/internal/store/store.go)
- [server/internal/store/workspace.go](../../server/internal/store/workspace.go)
- [server/internal/store/workspace_audit.go](../../server/internal/store/workspace_audit.go)
- [server/internal/store/workspace_models.go](../../server/internal/store/workspace_models.go)
- [server/internal/store/workspace_search.go](../../server/internal/store/workspace_search.go)
- [server/internal/store/workspace_settings.go](../../server/internal/store/workspace_settings.go)
- [server/internal/store/workspace_source.go](../../server/internal/store/workspace_source.go)
- [server/internal/store/workspace_sources.go](../../server/internal/store/workspace_sources.go)
- [server/internal/web/markup.go](../../server/internal/web/markup.go)
- [server/internal/web/render.go](../../server/internal/web/render.go)
- [server/internal/web/static/app.js](../../server/internal/web/static/app.js)
- [server/internal/web/static/index.html](../../server/internal/web/static/index.html)
- [server/internal/web/static/style.css](../../server/internal/web/static/style.css)
- [server/internal/web/static/workspace.html](../../server/internal/web/static/workspace.html)
- [server/internal/web/static/workspace.js](../../server/internal/web/static/workspace.js)
- [server/internal/web/web.go](../../server/internal/web/web.go)
- [server/internal/workspace/policy.go](../../server/internal/workspace/policy.go)

### Тесты, сценарии и фикстуры

- [server/cmd/sema/workspace_test.go](../../server/cmd/sema/workspace_test.go)
- [server/internal/api/browser_ui_audit_test.go](../../server/internal/api/browser_ui_audit_test.go)
- [server/internal/api/executor_build_test.go](../../server/internal/api/executor_build_test.go)
- [server/internal/api/executor_station_test.go](../../server/internal/api/executor_station_test.go)
- [server/internal/api/managed_station_test.go](../../server/internal/api/managed_station_test.go)
- [server/internal/api/managed_test.go](../../server/internal/api/managed_test.go)
- [server/internal/api/security_regress_test.go](../../server/internal/api/security_regress_test.go)
- [server/internal/api/testdata/executor-console.cjs](../../server/internal/api/testdata/executor-console.cjs)
- [server/internal/api/testdata/executor-hook.cjs](../../server/internal/api/testdata/executor-hook.cjs)
- [server/internal/api/testdata/executor-hooks.json](../../server/internal/api/testdata/executor-hooks.json)
- [server/internal/api/testdata/managed-cli.cjs](../../server/internal/api/testdata/managed-cli.cjs)
- [server/internal/api/testdata/managed-native.cjs](../../server/internal/api/testdata/managed-native.cjs)
- [server/internal/api/testdata/managed-pi.cjs](../../server/internal/api/testdata/managed-pi.cjs)
- [server/internal/api/testdata/workspace_settings.tsv](../../server/internal/api/testdata/workspace_settings.tsv)
- [server/internal/api/testdata/workspaces.json](../../server/internal/api/testdata/workspaces.json)
- [server/internal/api/workspace_access_test.go](../../server/internal/api/workspace_access_test.go)
- [server/internal/api/workspace_audit_test.go](../../server/internal/api/workspace_audit_test.go)
- [server/internal/api/workspace_centre_test.go](../../server/internal/api/workspace_centre_test.go)
- [server/internal/api/workspace_device_test.go](../../server/internal/api/workspace_device_test.go)
- [server/internal/api/workspace_draft_test.go](../../server/internal/api/workspace_draft_test.go)
- [server/internal/api/workspace_executor_test.go](../../server/internal/api/workspace_executor_test.go)
- [server/internal/api/workspace_legacy_queue_test.go](../../server/internal/api/workspace_legacy_queue_test.go)
- [server/internal/api/workspace_legacy_test.go](../../server/internal/api/workspace_legacy_test.go)
- [server/internal/api/workspace_local_test.go](../../server/internal/api/workspace_local_test.go)
- [server/internal/api/workspace_models_test.go](../../server/internal/api/workspace_models_test.go)
- [server/internal/api/workspace_outage_test.go](../../server/internal/api/workspace_outage_test.go)
- [server/internal/api/workspace_scenarios_test.go](../../server/internal/api/workspace_scenarios_test.go)
- [server/internal/api/workspace_search_test.go](../../server/internal/api/workspace_search_test.go)
- [server/internal/api/workspace_settings_test.go](../../server/internal/api/workspace_settings_test.go)
- [server/internal/api/workspace_sources_test.go](../../server/internal/api/workspace_sources_test.go)
- [server/internal/api/workspace_stand_test.go](../../server/internal/api/workspace_stand_test.go)
- [server/internal/api/workspace_sync_test.go](../../server/internal/api/workspace_sync_test.go)
- [server/internal/backup/security_regress_test.go](../../server/internal/backup/security_regress_test.go)
- [server/internal/backup/workspace_test.go](../../server/internal/backup/workspace_test.go)
- [server/internal/engine/executor_link_test.go](../../server/internal/engine/executor_link_test.go)
- [server/internal/engine/executor_test.go](../../server/internal/engine/executor_test.go)
- [server/internal/engine/managed_test.go](../../server/internal/engine/managed_test.go)
- [server/internal/engine/ssh_norule_test.go](../../server/internal/engine/ssh_norule_test.go)
- [server/internal/engine/workspace_headless_test.go](../../server/internal/engine/workspace_headless_test.go)
- [server/internal/store/executor_plan_test.go](../../server/internal/store/executor_plan_test.go)
- [server/internal/store/executor_test.go](../../server/internal/store/executor_test.go)
- [server/internal/store/managed_test.go](../../server/internal/store/managed_test.go)
- [server/internal/store/settings_door_test.go](../../server/internal/store/settings_door_test.go)
- [server/internal/store/workspace_sources_test.go](../../server/internal/store/workspace_sources_test.go)
- [server/internal/store/workspace_test.go](../../server/internal/store/workspace_test.go)
- [server/internal/workspace/policy_test.go](../../server/internal/workspace/policy_test.go)
- [server/tools/check-executor-station.sh](../../server/tools/check-executor-station.sh)
- [server/tools/check-workspace-upgrade.py](../../server/tools/check-workspace-upgrade.py)

### Документация и результаты

- [docs/GLOSSARY.md](../../docs/GLOSSARY.md)
- [docs/NAMES.md](../../docs/NAMES.md)
- [docs/Sema-Desktop-Workspaces-Backlog.md](../../docs/Sema-Desktop-Workspaces-Backlog.md)
- [docs/workspaces/README.md](../../docs/workspaces/README.md)
- [docs/workspaces/access.md](../../docs/workspaces/access.md)
- [docs/workspaces/agent-after.txt](../../docs/workspaces/agent-after.txt)
- [docs/workspaces/agent-before.txt](../../docs/workspaces/agent-before.txt)
- [docs/workspaces/architecture.md](../../docs/workspaces/architecture.md)
- [docs/workspaces/centre.md](../../docs/workspaces/centre.md)
- [docs/workspaces/cross-build.txt](../../docs/workspaces/cross-build.txt)
- [docs/workspaces/demo.html](../../docs/workspaces/demo.html)
- [docs/workspaces/evidence/centre-1280.jpg](../../docs/workspaces/evidence/centre-1280.jpg)
- [docs/workspaces/evidence/centre-320.jpg](../../docs/workspaces/evidence/centre-320.jpg)
- [docs/workspaces/evidence/centre-390.jpg](../../docs/workspaces/evidence/centre-390.jpg)
- [docs/workspaces/evidence/centre-768.jpg](../../docs/workspaces/evidence/centre-768.jpg)
- [docs/workspaces/evidence/centre-after-190.jpg](../../docs/workspaces/evidence/centre-after-190.jpg)
- [docs/workspaces/evidence/centre-after-240.jpg](../../docs/workspaces/evidence/centre-after-240.jpg)
- [docs/workspaces/evidence/centre-before-190.jpg](../../docs/workspaces/evidence/centre-before-190.jpg)
- [docs/workspaces/evidence/centre-before-240.jpg](../../docs/workspaces/evidence/centre-before-240.jpg)
- [docs/workspaces/evidence/centre-chat.jpg](../../docs/workspaces/evidence/centre-chat.jpg)
- [docs/workspaces/evidence/centre-desktop-back.jpg](../../docs/workspaces/evidence/centre-desktop-back.jpg)
- [docs/workspaces/evidence/centre-desktop-button.jpg](../../docs/workspaces/evidence/centre-desktop-button.jpg)
- [docs/workspaces/evidence/centre-desktop-compact.jpg](../../docs/workspaces/evidence/centre-desktop-compact.jpg)
- [docs/workspaces/evidence/centre-desktop-no-button.jpg](../../docs/workspaces/evidence/centre-desktop-no-button.jpg)
- [docs/workspaces/evidence/centre-desktop-reopen.jpg](../../docs/workspaces/evidence/centre-desktop-reopen.jpg)
- [docs/workspaces/evidence/centre-desktop-tight.jpg](../../docs/workspaces/evidence/centre-desktop-tight.jpg)
- [docs/workspaces/evidence/centre-desktop-wide.jpg](../../docs/workspaces/evidence/centre-desktop-wide.jpg)
- [docs/workspaces/evidence/centre-geometry.json](../../docs/workspaces/evidence/centre-geometry.json)
- [docs/workspaces/evidence/centre-height.json](../../docs/workspaces/evidence/centre-height.json)
- [docs/workspaces/evidence/centre.txt](../../docs/workspaces/evidence/centre.txt)
- [docs/workspaces/evidence/chat-after.jpg](../../docs/workspaces/evidence/chat-after.jpg)
- [docs/workspaces/evidence/chat-before.jpg](../../docs/workspaces/evidence/chat-before.jpg)
- [docs/workspaces/evidence/checks.txt](../../docs/workspaces/evidence/checks.txt)
- [docs/workspaces/evidence/demo-agents.jpg](../../docs/workspaces/evidence/demo-agents.jpg)
- [docs/workspaces/evidence/demo-conflict.jpg](../../docs/workspaces/evidence/demo-conflict.jpg)
- [docs/workspaces/evidence/demo-web.jpg](../../docs/workspaces/evidence/demo-web.jpg)
- [docs/workspaces/evidence/executor-acceptance.txt](../../docs/workspaces/evidence/executor-acceptance.txt)
- [docs/workspaces/evidence/executor-graph.jpg](../../docs/workspaces/evidence/executor-graph.jpg)
- [docs/workspaces/evidence/executor-paused.jpg](../../docs/workspaces/evidence/executor-paused.jpg)
- [docs/workspaces/evidence/executors-resumed.jpg](../../docs/workspaces/evidence/executors-resumed.jpg)
- [docs/workspaces/evidence/executors.jpg](../../docs/workspaces/evidence/executors.jpg)
- [docs/workspaces/evidence/managed.txt](../../docs/workspaces/evidence/managed.txt)
- [docs/workspaces/evidence/model-focus.json](../../docs/workspaces/evidence/model-focus.json)
- [docs/workspaces/evidence/model-late.json](../../docs/workspaces/evidence/model-late.json)
- [docs/workspaces/evidence/path-mac.png](../../docs/workspaces/evidence/path-mac.png)
- [docs/workspaces/evidence/path-map.png](../../docs/workspaces/evidence/path-map.png)
- [docs/workspaces/evidence/path-web.png](../../docs/workspaces/evidence/path-web.png)
- [docs/workspaces/evidence/profile-after.jpg](../../docs/workspaces/evidence/profile-after.jpg)
- [docs/workspaces/evidence/profile-before.jpg](../../docs/workspaces/evidence/profile-before.jpg)
- [docs/workspaces/evidence/settings-after.jpg](../../docs/workspaces/evidence/settings-after.jpg)
- [docs/workspaces/evidence/settings-conflict.jpg](../../docs/workspaces/evidence/settings-conflict.jpg)
- [docs/workspaces/evidence/settings-repeat.jpg](../../docs/workspaces/evidence/settings-repeat.jpg)
- [docs/workspaces/evidence/settings-sync-initial.jpg](../../docs/workspaces/evidence/settings-sync-initial.jpg)
- [docs/workspaces/evidence/settings-sync.jpg](../../docs/workspaces/evidence/settings-sync.jpg)
- [docs/workspaces/evidence/settings-sync.txt](../../docs/workspaces/evidence/settings-sync.txt)
- [docs/workspaces/evidence/test-teardown.txt](../../docs/workspaces/evidence/test-teardown.txt)
- [docs/workspaces/executor-acceptance.md](../../docs/workspaces/executor-acceptance.md)
- [docs/workspaces/executors.md](../../docs/workspaces/executors.md)
- [docs/workspaces/files.md](../../docs/workspaces/files.md)
- [docs/workspaces/forms.tsv](../../docs/workspaces/forms.tsv)
- [docs/workspaces/http.tsv](../../docs/workspaces/http.tsv)
- [docs/workspaces/linux-amd64.txt](../../docs/workspaces/linux-amd64.txt)
- [docs/workspaces/linux-arm64.txt](../../docs/workspaces/linux-arm64.txt)
- [docs/workspaces/migration.md](../../docs/workspaces/migration.md)
- [docs/workspaces/model-routes.tsv](../../docs/workspaces/model-routes.tsv)
- [docs/workspaces/models.md](../../docs/workspaces/models.md)
- [docs/workspaces/remaining.md](../../docs/workspaces/remaining.md)
- [docs/workspaces/scenarios.txt](../../docs/workspaces/scenarios.txt)
- [docs/workspaces/server-after.txt](../../docs/workspaces/server-after.txt)
- [docs/workspaces/server-before.txt](../../docs/workspaces/server-before.txt)
- [docs/workspaces/settings-raw.tsv](../../docs/workspaces/settings-raw.tsv)
- [docs/workspaces/settings.md](../../docs/workspaces/settings.md)
- [docs/workspaces/startup.tsv](../../docs/workspaces/startup.tsv)
- [docs/workspaces/storage.md](../../docs/workspaces/storage.md)
- [docs/workspaces/verification.md](../../docs/workspaces/verification.md)

### OpenSpec

- [openspec/changes/agent-executors/.openspec.yaml](../../openspec/changes/agent-executors/.openspec.yaml)
- [openspec/changes/agent-executors/design.md](../../openspec/changes/agent-executors/design.md)
- [openspec/changes/agent-executors/proposal.md](../../openspec/changes/agent-executors/proposal.md)
- [openspec/changes/agent-executors/specs/agent-executors/spec.md](../../openspec/changes/agent-executors/specs/agent-executors/spec.md)
- [openspec/changes/agent-executors/tasks.md](../../openspec/changes/agent-executors/tasks.md)
- [openspec/changes/settings-draft-conflicts/.openspec.yaml](../../openspec/changes/settings-draft-conflicts/.openspec.yaml)
- [openspec/changes/settings-draft-conflicts/design.md](../../openspec/changes/settings-draft-conflicts/design.md)
- [openspec/changes/settings-draft-conflicts/proposal.md](../../openspec/changes/settings-draft-conflicts/proposal.md)
- [openspec/changes/settings-draft-conflicts/specs/settings-draft-conflicts/spec.md](../../openspec/changes/settings-draft-conflicts/specs/settings-draft-conflicts/spec.md)
- [openspec/changes/settings-draft-conflicts/tasks.md](../../openspec/changes/settings-draft-conflicts/tasks.md)
- [openspec/changes/workspace-access/.openspec.yaml](../../openspec/changes/workspace-access/.openspec.yaml)
- [openspec/changes/workspace-access/design.md](../../openspec/changes/workspace-access/design.md)
- [openspec/changes/workspace-access/proposal.md](../../openspec/changes/workspace-access/proposal.md)
- [openspec/changes/workspace-access/specs/workspace-access/spec.md](../../openspec/changes/workspace-access/specs/workspace-access/spec.md)
- [openspec/changes/workspace-access/tasks.md](../../openspec/changes/workspace-access/tasks.md)
- [openspec/changes/workspace-centre/.openspec.yaml](../../openspec/changes/workspace-centre/.openspec.yaml)
- [openspec/changes/workspace-centre/design.md](../../openspec/changes/workspace-centre/design.md)
- [openspec/changes/workspace-centre/proposal.md](../../openspec/changes/workspace-centre/proposal.md)
- [openspec/changes/workspace-centre/specs/workspace-centre/spec.md](../../openspec/changes/workspace-centre/specs/workspace-centre/spec.md)
- [openspec/changes/workspace-centre/tasks.md](../../openspec/changes/workspace-centre/tasks.md)
- [openspec/changes/workspace-inventory/.openspec.yaml](../../openspec/changes/workspace-inventory/.openspec.yaml)
- [openspec/changes/workspace-inventory/design.md](../../openspec/changes/workspace-inventory/design.md)
- [openspec/changes/workspace-inventory/proposal.md](../../openspec/changes/workspace-inventory/proposal.md)
- [openspec/changes/workspace-inventory/tasks.md](../../openspec/changes/workspace-inventory/tasks.md)
- [openspec/changes/workspace-local-start/.openspec.yaml](../../openspec/changes/workspace-local-start/.openspec.yaml)
- [openspec/changes/workspace-local-start/design.md](../../openspec/changes/workspace-local-start/design.md)
- [openspec/changes/workspace-local-start/proposal.md](../../openspec/changes/workspace-local-start/proposal.md)
- [openspec/changes/workspace-local-start/specs/workspace-local-start/spec.md](../../openspec/changes/workspace-local-start/specs/workspace-local-start/spec.md)
- [openspec/changes/workspace-local-start/tasks.md](../../openspec/changes/workspace-local-start/tasks.md)
- [openspec/changes/workspace-model-catalog/.openspec.yaml](../../openspec/changes/workspace-model-catalog/.openspec.yaml)
- [openspec/changes/workspace-model-catalog/design.md](../../openspec/changes/workspace-model-catalog/design.md)
- [openspec/changes/workspace-model-catalog/proposal.md](../../openspec/changes/workspace-model-catalog/proposal.md)
- [openspec/changes/workspace-model-catalog/specs/workspace-model-catalog/spec.md](../../openspec/changes/workspace-model-catalog/specs/workspace-model-catalog/spec.md)
- [openspec/changes/workspace-model-catalog/tasks.md](../../openspec/changes/workspace-model-catalog/tasks.md)
- [openspec/changes/workspace-settings/.openspec.yaml](../../openspec/changes/workspace-settings/.openspec.yaml)
- [openspec/changes/workspace-settings/design.md](../../openspec/changes/workspace-settings/design.md)
- [openspec/changes/workspace-settings/proposal.md](../../openspec/changes/workspace-settings/proposal.md)
- [openspec/changes/workspace-settings/specs/workspace-settings/spec.md](../../openspec/changes/workspace-settings/specs/workspace-settings/spec.md)
- [openspec/changes/workspace-settings/tasks.md](../../openspec/changes/workspace-settings/tasks.md)
- [openspec/changes/workspace-storage/.openspec.yaml](../../openspec/changes/workspace-storage/.openspec.yaml)
- [openspec/changes/workspace-storage/design.md](../../openspec/changes/workspace-storage/design.md)
- [openspec/changes/workspace-storage/proposal.md](../../openspec/changes/workspace-storage/proposal.md)
- [openspec/changes/workspace-storage/specs/workspace-storage/spec.md](../../openspec/changes/workspace-storage/specs/workspace-storage/spec.md)
- [openspec/changes/workspace-storage/tasks.md](../../openspec/changes/workspace-storage/tasks.md)

### Макет

- [design/SettingsConflict.dc.html](../../design/SettingsConflict.dc.html)

## Desktop

Ветка `test/workspace-launch`. Всего файлов — 10.

- `README.md`
- `scripts/check-workspace-mac.py`
- `src/api.rs`
- `src/draft.rs`
- `src/dsl.rs`
- `src/main.rs`
- `src/server.rs`
- `src/server/profile.rs`
- `src/server/workspace_launch.rs`
- `src/view.rs`

План Desktop расположен в общем корне OpenSpec в `openspec/changes/desktop-profile-lock/`. Исходники sema-desk на Swift не менялись. Восстановление уже настроенных хуков Codex относится только к локальному окружению.

## Станция

Ветка `feat/workspace-executors`. Всего файлов — 19.

- `cmd/semaagent/executor_stop.go`
- `cmd/semaagent/executor_task.go`
- `cmd/semaagent/executor_task_test.go`
- `cmd/semaagent/executors.go`
- `cmd/semaagent/executors_test.go`
- `cmd/semaagent/fleet.go`
- `cmd/semaagent/hook.go`
- `cmd/semaagent/local.go`
- `cmd/semaagent/main.go`
- `cmd/semaagent/managed.go`
- `cmd/semaagent/managed_cli.go`
- `cmd/semaagent/managed_test.go`
- `cmd/semaagent/managed_unix.go`
- `cmd/semaagent/managed_windows.go`
- `cmd/semaagent/mcp.go`
- `cmd/semaagent/proxy.go`
- `cmd/semaagent/role.go`
- `integrations/README.md`
- `integrations/managed.md`
