import { useId, useState } from "react";
import type { ReactNode } from "react";
import { CircleAlert, Plus, X } from "lucide-react";
import { request, resource } from "../api.ts";
import { useDashboard } from "../context.ts";
import type { Overlay } from "../context.ts";
import { changes, dependenciesOf, editable, hasRedaction, link, matches } from "../domain.ts";
import { useAction } from "../live.ts";
import { useLocale } from "../locale.tsx";
import { taskKinds, thinkingLevels } from "../types.ts";
import type { Policy, Project, Task, Worker } from "../types.ts";
import { ProjectModels } from "./ProjectModels.tsx";
import { CheckField, Field, FormFooter, IconButton, Modal, Paged, SearchBox } from "./UI.tsx";
import "./FormGuidance.css";

type Editor = Exclude<Overlay, { kind: "search" | "navigation" }>;
type Requirement = [label: string, field?: string];

// Keep the missing fields visible beside the disabled action, even when its form scrolls.
function FormGuidance({ items }: { items: Requirement[] }) {
  const { t } = useLocale();
  return <div className="form-guidance" role="status" aria-atomic="true">
    {items.length > 0 && <>
      <strong>{t("입력 확인", "Check fields")}</strong>
      <div className="row wrap">{items.map(([label, target]) => target ?
        <button key={target} className="text-button" type="button"
          title={t("항목으로 이동", "Go to field")} onClick={event => {
            const field = event.currentTarget.form?.querySelector<HTMLElement>(target);
            field?.focus({ preventScroll: true });
            field?.scrollIntoView({ block: "center" });
          }}>{label}<span className="sr-only">{t(" · 항목으로 이동", " · Go to field")}</span></button> : <span key={label}>{label}</span>)}</div>
    </>}
  </div>;
}

function EditorDialog({ title, submit, save, children, disabled, requirements, danger, compact, message }: {
  title: string; submit: string; save: () => Promise<void>; children: ReactNode;
  disabled?: boolean; requirements?: Requirement[]; danger?: boolean; compact?: boolean; message?: string;
}) {
  const { notify, close, refresh, connection } = useDashboard();
  const { run, pending, error } = useAction();
  const { t } = useLocale();
  const blocked = disabled || !!requirements?.length || connection === "offline";
  return <Modal title={title} onClose={close} busy={pending} className={compact ? "compact" : "editor"}>
    <form onSubmit={event => {
      event.preventDefault();
      if (blocked || pending) return;
      void run(async () => {
        await save();
        close();
        refresh();
        notify(message ?? t("저장했습니다.", "Changes saved."));
      });
    }}>
      <div className="form-body" tabIndex={compact ? 0 : undefined}>{children}</div>
      {requirements && !pending && connection !== "offline" && <FormGuidance items={requirements} />}
      <FormFooter label={submit} onClose={close} error={connection === "offline" ? t("허브 연결이 끊겼습니다.", "Hub disconnected.") : error}
        pending={pending} disabled={blocked} danger={danger} />
    </form>
  </Modal>;
}

function toggle<T>(items: T[], item: T) {
  return items.includes(item) ? items.filter(i => i !== item) : [...items, item];
}
function lines(value: string) {
  return [...new Set(value.split("\n").map(line => line.trim()).filter(Boolean))];
}
const utf8 = new TextEncoder();

// Only accept the GitHub remotes recognized by gitops. Never resolve a URL or
// normalize dot segments, credentials, percent escapes, queries or fragments.
function repository(value: string) {
  if (!value.trim()) return "";
  const repo = value.trim().replace(/^(?:https:\/\/github\.com(?::443)?\/|ssh:\/\/git@github\.com(?::22)?\/|git@github\.com:)/i, "")
    .replace(/\/$/, "").replace(/\.git$/i, "");
  const parts = /^([a-z0-9][a-z0-9-]{0,38})\/([a-z0-9_.-]{1,100})$/i.exec(repo);
  if (!parts || parts[1].endsWith("-") || parts[2] === "." || parts[2] === ".." || /\.git$/i.test(repo)) return null;
  return repo;
}

export function ProjectPicker({ value, set, disabled }: { value: string; set: (id: string) => void; disabled?: boolean }) {
  const { all } = useDashboard();
  const { t } = useLocale();
  return <Field label={t("프로젝트", "Project")}>
    <select name="project_id" required disabled={disabled} value={value} onChange={e => set(e.target.value)}>
      <option disabled value="">{t("프로젝트 선택", "Choose a project")}</option>
      {all.projects.map(p => <option key={p.id} value={p.id}>{p.name}</option>)}
    </select>
  </Field>;
}

function ModelFields({ model, setModel, thinking, setThinking, allowed, assignedWorker, live, persistent }: {
  allowed?: string[]; assignedWorker?: string; live?: boolean; persistent?: boolean;
  model: string; setModel: (value: string) => void; thinking: string; setThinking: (value: string) => void;
}) {
  const { t, term } = useLocale();
  const { all } = useDashboard();
  const restricted = !!allowed?.length;
  const ids = new Set(all.models.filter(m => !restricted || !assignedWorker || m.worker_id === assignedWorker).map(m => m.id));
  const list = useId();
  const continuous = thinking === "persistent" || (!thinking && persistent);
  const native = all.models.some(m => m.id === model.trim() && (!assignedWorker || m.worker_id === assignedWorker) &&
    m.thinking_levels?.includes("persistent"));
  const invalid = restricted && model && !allowed.includes(model);
  return <>
    <Field label={t("모델", "Model")} hint={invalid ? t("이 프로젝트에서 허용한 모델을 선택하세요.", "Choose a permitted project model.") :
      restricted ? t(`프로젝트 허용 모델 ${allowed.length}개`, `Allowed models for this project · ${allowed.length}`) :
        t("등록된 공급자/모델 ID 또는 자동 선택", "Registered provider/model ID, or leave blank")}>
      {restricted ? <select name="model" value={model} onChange={e => setModel(e.target.value)}>
        {invalid && <option value={model} disabled>{t("모델 선택", "Choose a model")}</option>}
        {!live && <option value="">{term("auto")}</option>}
        {allowed.map(id => <option key={id} value={id} disabled={!!assignedWorker && !ids.has(id) && id !== model}>
          {id}{!ids.has(id) && t(" · 현재 미감지", " · Not detected")}
        </option>)}
      </select> : <>
        <input list={list} placeholder={term("auto")} value={model} onChange={e => setModel(e.target.value)} autoComplete="off" />
        <datalist id={list}>{[...ids].sort().map(id => <option key={id} value={id} />)}</datalist>
      </>}
    </Field>
    <Field label={t("추론 수준", "Thinking level")} hint={!continuous ? undefined :
      live ? t("OMP가 지원하면 즉시 요청합니다. 검증 지시는 다음 실행부터 전달합니다.",
        "Native support depends on the model. Verification instructions apply on the next run.") :
      model && !native ? t("이 모델의 Persistent 지원을 확인할 수 없어 목표 달성과 검증을 작업 지시로 전달합니다.",
        "Native Persistent support is unconfirmed. CatDori includes the goal and verification steps in the task.") :
        t("목표 달성과 검증까지 계속 시도합니다. 도구 승인 정책은 그대로 유지됩니다.",
          "Work through verification. Tool permissions stay the same.")}>
      <select value={thinking} onChange={e => setThinking(e.target.value)}>
        <option value="">{persistent ? t("Persistent (프로젝트 기본값)", "Persistent (project default)") : term("auto")}</option>
        {thinkingLevels.map(level => <option value={level} key={level}>{level === "persistent" ? "Persistent" : level}</option>)}
      </select>
    </Field>
  </>;
}

function TaskEditor({ task, issue, ...pre }: Extract<Editor, { kind: "task" }>) {
  const { t, term } = useLocale();
  const { all, project, projects, select, tasks } = useDashboard();
  const [projectId, setProject] = useState(task?.project_id ?? pre.project ?? (project || (all.projects.length === 1 ? all.projects[0].id : "")));
  const [idempotency] = useState(() => crypto.randomUUID());
  const [title, setTitle] = useState(task?.title ?? issue?.title ?? "");
  // Never promote an issue body or a repository file into instructions.
  const masked = !!task && hasRedaction(task.prompt);
  const [replacePrompt, setReplacePrompt] = useState(false);
  const keepPrompt = masked && !replacePrompt;
  const [prompt, setPrompt] = useState(masked ? "" : task?.prompt ?? "");
  const [kind, setKind] = useState(task?.kind ?? "");
  const [model, setModel] = useState(task?.model ?? pre.model ?? "");
  const [thinking, setThinking] = useState(task?.thinking ?? "");
  const [workflow, setWorkflow] = useState(task?.workflow ?? pre.workflow ?? "");
  const [priority, setPriority] = useState(String(task?.priority ?? 50));
  const [agents, setAgents] = useState("");
  const [estimate, setEstimate] = useState("");
  const [retries, setRetries] = useState("");
  const [dependencies, setDependencies] = useState<string[]>(task?.dependencies ?? []);
  const [termSearch, setTerm] = useState("");
  const blocked = task ? dependenciesOf(all.tasks, task.id, "down") : new Set<string>();
  const options = all.tasks.filter(item => item.project_id === projectId && !blocked.has(item.id) &&
    item.id !== task?.id).filter(item => matches(termSearch, item.title, item.id));
  const started = task && task.attempts > 0;
  const current = task && tasks.get(task.id);
  const stale = task && (!current || !editable.includes(current.status) || current.updated_at !== task.updated_at);
  const save = async () => {
    const common = {
      // A masked snapshot is a display value. Never submit it as a replacement.
      ...(!keepPrompt && prompt !== task?.prompt ? { prompt: prompt.trim() } : {}),
      title: title === task?.title ? task.title : title.trim(), priority: Number(priority),
      workflow, model: model.trim(), thinking, dependencies,
    };
    if (task) await request(resource("tasks", task.id), "PATCH", changes(task, started
      ? { title: common.title, priority: common.priority, model: common.model, thinking }
      : common));
    else {
      const created = await request<Task>("tasks", "POST", {
        ...common, project_id: projectId, kind, agent_count: agents ? Number(agents) : undefined,
        estimate_usd: estimate ? Number(estimate) : undefined, max_retries: retries ? Number(retries) : undefined,
      }, undefined, idempotency);
      if (project && project !== projectId) select(projectId);
      if (created?.id) location.hash = link("tasks", created.id);
    }
  };
  const selected = projects.get(projectId);
  const requirements: Requirement[] = [];
  if (!selected) requirements.push([t("프로젝트 선택", "Select a project"), "[name=project_id]"]);
  if (started && !title.trim()) requirements.push([t("제목 입력", "Enter a title"), "[name=title]"]);
  if (utf8.encode(title.trim()).length > 512) requirements.push([t("제목 512바이트 이내", "Title up to 512 bytes"), "[name=title]"]);
  if (!keepPrompt && !started) {
    if (!prompt.trim()) requirements.push([t("작업 지시 입력", "Enter instructions"), "[name=prompt]"]);
    else if (masked && hasRedaction(prompt)) requirements.push([t("작업 지시에서 가림 표시 제거", "Remove masked text from instructions"), "[name=prompt]"]);
    else if (utf8.encode(prompt.trim()).length > 64_000) requirements.push([t("작업 지시 64,000바이트 이내", "Instructions up to 64,000 bytes"), "[name=prompt]"]);
  }
  if (selected?.allowed_models?.length && model && !selected.allowed_models.includes(model))
    requirements.push([t("허용 모델 선택", "Select an allowed model"), "[name=model]"]);
  if (dependencies.length > 128) requirements.push([t("선행 작업 최대 128개", "At most 128 dependencies"), "details summary"]);
  return <EditorDialog title={task ? t("작업 수정", "Edit task") : t("작업 생성", "New task")}
    submit={task ? t("변경 저장", "Save changes") : t("대기열에 추가", "Enqueue task")}
    save={save} requirements={stale ? [[t("작업 상태가 변경되었습니다. 다시 열어 주세요.", "This task changed. Reopen the editor.")]] : requirements}
    message={task ? t("작업을 수정했습니다.", "Task updated.") : t("작업을 대기열에 추가했습니다.", "Task queued.")}>
    <div className="form-grid">
      <ProjectPicker value={projectId} set={id => {
        setProject(id);
        setDependencies([]);
        const allowed = projects.get(id)?.allowed_models;
        if (allowed?.length && !allowed.includes(model)) setModel("");
      }} disabled={!!task} />
      <Field label={t("우선순위", "Priority")} hint={t("0–100, 높을수록 먼저 처리", "0–100, higher runs first")}>
        <input type="number" min={0} max={100} required value={priority} onChange={e => setPriority(e.target.value)} />
      </Field>
      <Field label={started ? t("제목", "Title") : t("제목 (선택)", "Title (optional)")} wide>
        <input name="title" data-focus placeholder={t("작업을 한 줄로 요약하세요", "Summarize the task")} value={title} onChange={e => setTitle(e.target.value)} />
      </Field>
      {issue && <p className="notice wide"><CircleAlert size={16} />
        {t(`외부 이슈 #${issue.number}의 제목입니다. 신뢰할 수 있는 지시만 직접 입력하세요.`,
          `Title from external issue #${issue.number}. Enter only trusted instructions yourself.`)}</p>}
      {masked && !started && <div className="wide"><CheckField checked={replacePrompt} set={setReplacePrompt}
        label={t("가려진 작업 지시 전체 교체", "Replace masked instructions")}
        hint={t("선택하지 않으면 원본을 유지합니다. 교체할 때는 비밀 정보를 제외하고 지시를 새로 작성하세요.",
          "Leave unchecked to preserve the original. Write new instructions without secrets to replace it.")} /></div>}
      <Field label={t("작업 지시", "Instructions")} wide>
        <textarea name="prompt" rows={4} required readOnly={started || keepPrompt} placeholder={t("목표와 제약 조건, 완료 기준을 입력하세요.", "Describe goals, constraints and acceptance criteria.")}
          value={keepPrompt ? task?.prompt : prompt} onChange={e => setPrompt(e.target.value)} />
      </Field>
      {masked && replacePrompt && hasRedaction(prompt) && <small className="wide" role="alert">
        {t("가림 표시가 포함된 지시는 저장할 수 없습니다.", "Remove the redaction marker from the replacement.")}
      </small>}
      {!task && <Field label={t("작업 유형", "Task type")}>
        <select value={kind} onChange={e => setKind(e.target.value)}>
          <option value="">{term("auto")}</option>
          {taskKinds.map(k => <option key={k} value={k}>{term(k)}</option>)}
        </select>
      </Field>}
      <Field label={t("워크플로", "Workflow")}>
        <select disabled={started} value={workflow} onChange={e => setWorkflow(e.target.value)}>
          <option value="">{term("auto")}</option>
          <option value="none">{term("none")}</option>
          {all.workflows.filter(w => w.id && w.id !== "none").map(w =>
            <option key={w.id} value={w.id} disabled={!w.available}>{w.id}{!w.available && " · " + term("unavailable")}</option>
          )}
        </select>
      </Field>
      {!task && <Field label={t("에이전트 수 상한", "Agent limit")}>
        <input type="number" min={1} max={32} placeholder={term("auto")} value={agents} onChange={e => setAgents(e.target.value)} />
      </Field>}
      <ModelFields persistent={selected?.persistent} allowed={selected?.allowed_models} model={model} setModel={setModel} thinking={thinking} setThinking={setThinking} />
      {selected?.auto_approve && <div className="notice warn wide">
        {t("이 프로젝트는 수정 작업에서 파일 변경과 셸 명령을 자동 승인합니다.",
          "This project auto-approves file changes and shell commands on writable tasks.")}
      </div>}
      {!task && <>
        <Field label={t("최대 재시도 횟수", "Retry limit")}>
          <input type="number" min={0} max={5} placeholder="1" value={retries} onChange={e => setRetries(e.target.value)} />
        </Field>
        <Field label={t("예상 비용 (USD/턴)", "Estimated cost (USD/turn)")}>
          <input type="number" min={0} step="any" placeholder={term("unknown")} value={estimate} onChange={e => setEstimate(e.target.value)} />
        </Field>
      </>}
    </div>
    {selected && <details className="advanced" open={!!task?.dependencies?.length || undefined}>
      <summary>{t("선행 작업", "Dependencies")} · {dependencies.length}</summary>
      <div className="stack small">
        <SearchBox value={termSearch} set={setTerm} label={t("선행 작업 검색", "Search dependencies")} />
        <div className="choice-list">
          {!!options.length && <Paged items={options} size={40}>{rows => rows.map(item => <CheckField key={item.id} label={item.title}
            hint={term(item.status) + " · " + item.id} disabled={started} checked={dependencies.includes(item.id)}
            set={() => setDependencies(toggle(dependencies, item.id))} />)}</Paged>}
          {!options.length && <small>{t("선택할 작업이 없습니다.", "No tasks available.")}</small>}
        </div>
      </div>
    </details>}
    {selected && <small className="row wrap">{t("프로젝트 정책", "Project policy")}
      <span>Git Worktree · {term(selected.worktree ? "enabled" : "disabled")}</span>
      <span>Auto PR · {term(selected.auto_pr ? "enabled" : "disabled")}</span>
      <span>Auto Merge · {term(selected.auto_merge ? "enabled" : "disabled")}</span>
    </small>}
  </EditorDialog>;
}

function ProjectEditor({ project }: { project?: Project }) {
  const { t } = useLocale();
  const { all, projects, select } = useDashboard();
  const [name, setName] = useState(project?.name ?? "");
  const [path, setPath] = useState(project?.path ?? "");
  const [allowedModels, setAllowedModels] = useState(project?.allowed_models ?? []);
  const [limited, setLimited] = useState(allowedModels.length > 0);
  const [persistent, setPersistent] = useState(!!project?.persistent);
  const [autoApprove, setAutoApprove] = useState(!!project?.auto_approve);
  const [repo, setRepo] = useState(project?.repo ?? "");
  const [base, setBase] = useState(project?.base ?? "main");
  const masked = !!project?.test?.some(hasRedaction);
  const [replaceTest, setReplaceTest] = useState(false);
  const keepTest = masked && !replaceTest;
  const [test, setTest] = useState(masked ? [] : project?.test ?? []);
  const [worktree, setWorktree] = useState(project?.worktree ?? true);
  const [autoPR, setAutoPR] = useState(project?.auto_pr ?? false);
  const [autoMerge, setAutoMerge] = useState(project?.auto_merge ?? false);
  const [checks, setChecks] = useState((project?.required_checks ?? []).join("\n"));
  const [paths, setPaths] = useState(project?.paths ?? {});
  const workers = all.workers.filter(w => w.host);
  const stale = project && JSON.stringify(projects.get(project.id)) !== JSON.stringify(project);
  const publish = worktree && autoPR;
  const repoName = repository(repo);
  const branch = base.trim();
  const requirements: Requirement[] = [];
  if (!name.trim()) requirements.push([t("프로젝트 이름 입력", "Enter a project name"), "[name=project_name]"]);
  else if (utf8.encode(name.trim()).length > 128)
    requirements.push([t("프로젝트 이름 128바이트 이내", "Project name up to 128 bytes"), "[name=project_name]"]);
  if (!path.trim()) requirements.push([t("프로젝트 경로 입력", "Enter the project path"), "[name=project_path]"]);
  if (limited && !allowedModels.length)
    requirements.push([t("허용 모델 선택", "Select an allowed model"), ".project-models input[type=search]"]);
  if (repoName === null) requirements.push([t("GitHub 저장소 형식 확인", "Check the GitHub repository format"), "[name=repo]"]);
  else if (publish && !repoName) requirements.push([t("GitHub 저장소 입력", "Enter a GitHub repository"), "[name=repo]"]);
  if (publish && (!branch || branch === "HEAD" || /^(refs|origin)\//.test(branch)))
    requirements.push([t("기본 브랜치 이름만 입력", "Enter a short base branch name"), "[name=base]"]);
  else if (branch && (!/^[A-Za-z0-9_][A-Za-z0-9_./-]*$/.test(branch) || branch.includes("..") || branch.endsWith("/")))
    requirements.push([t("기본 브랜치 형식 확인", "Check the base branch format"), "[name=base]"]);
  if (keepTest && !worktree) requirements.push([t("가려진 테스트 명령 삭제 확인", "Confirm removal of the masked command"), ".remove-test input"]);
  if (worktree && !keepTest) {
    const hidden = test.findIndex(hasRedaction);
    if (publish && !test.length) requirements.push([t("테스트 명령 추가", "Add a test command"), "[name=add_command]"]);
    else if (test.length && !test[0].trim()) requirements.push([t("실행 파일 입력", "Enter the executable"), "[name=test_0]"]);
    else if (masked && hidden >= 0) requirements.push([t("테스트 명령에서 가림 표시 제거", "Remove masked text from the command"), "[name=test_" + hidden + "]"]);
  }
  if (publish && autoMerge && !checks.trim())
    requirements.push([t("필수 CI 검사 입력", "Enter required CI checks"), "[name=checks]"]);
  const save = async () => {
    if (repoName === null) return;
    const body = {
      name: name.trim(), path: path.trim(), repo: repoName, base: branch,
      ...(persistent || project?.persistent ? { persistent } : {}),
      ...(autoApprove || project?.auto_approve ? { auto_approve: autoApprove } : {}),
      ...(limited || project?.allowed_models?.length ? { allowed_models: limited ? allowedModels : [] } : {}),
      ...(!keepTest ? { test: worktree ? test : [] } : {}),
      paths: Object.fromEntries(Object.entries(paths).filter(([, value]) => value.trim())),
      worktree, auto_pr: publish, auto_merge: publish && autoMerge, required_checks: lines(checks),
    };
    if (project) await request(resource("projects", project.id), "PATCH", changes(project, body));
    else {
      const newProject = await request<Project>("projects", "POST", body);
      if (newProject?.id) {
        select(newProject.id);
        location.hash = link("projects", newProject.id);
      }
    }
  };
  return <EditorDialog title={project ? t("프로젝트 수정", "Edit project") : t("프로젝트 추가", "Add project")}
    submit={project ? t("변경 저장", "Save changes") : t("프로젝트 추가", "Add project")} save={save}
    requirements={stale ? [[t("프로젝트가 변경되었습니다. 다시 열어 주세요.", "This project changed. Reopen the editor.")]] : requirements}>
    <Field label={t("프로젝트 이름", "Project name")}>
      <input name="project_name" data-focus required value={name} onChange={e => setName(e.target.value)} />
    </Field>
    <Field label={t("허브의 프로젝트 경로", "Project path on hub")} hint={t("절대 경로는 로컬 전용입니다. 원격 워커 경로를 별도로 지정할 수 있습니다. 상대 경로는 SSH 전용입니다.", "Absolute paths are local unless mapped per remote worker below. Relative paths are SSH-only.")}>
      <input name="project_path" className="mono" placeholder="/srv/projects/…" required value={path} onChange={e => setPath(e.target.value)} />
    </Field>
    <div className="project-policy stack small">
      <CheckField label={t("Persistent 모드", "Persistent mode")} checked={persistent} set={setPersistent}
        hint={t("새 작업에서 목표 달성부터 결과 검증까지 계속 시도하도록 지시합니다. 시간과 비용 한도는 유지됩니다.",
          "New tasks work toward a verified result within the time and cost limits.")} />
      <CheckField label={t("도구 실행 자동 승인", "Auto-approve tools")} checked={autoApprove} set={setAutoApprove}
        hint={t("허브에서 승인을 요구해도 이 프로젝트의 수정 작업에서는 파일 변경과 셸 명령을 자동으로 허용합니다.",
          "Allow file changes and shell commands on writable tasks, overriding the hub approval default.")} />
      {autoApprove && <div className="notice warn" role="status">
        {t("운영자, 메신저, 일정에서 시작한 작업에도 적용됩니다. 신뢰하는 프로젝트에서만 켜세요.",
          "Includes tasks started by operators, messengers and schedules. Enable only for trusted projects.")}
      </div>}
    </div>
    <ProjectModels limited={limited} setLimited={setLimited} selected={allowedModels}
      toggle={id => setAllowedModels(old => toggle(old, id))} />
    <CheckField label={t("Git worktree로 작업 격리", "Isolate tasks with Git worktrees")}
      hint={t("변경 내용은 자동 커밋됩니다. Git 저장소가 아니면 해제하세요.", "Changes are committed automatically. Disable for non-Git projects.")}
      checked={worktree} set={checked => { setWorktree(checked); setReplaceTest(false); }} />
    <div className="form-grid">
      <Field label={t("GitHub 저장소", "GitHub repository")} hint={repoName === null
        ? t("owner/repo 또는 GitHub 저장소 주소만 입력하세요. 인증 정보나 하위 경로는 제외하세요.",
          "Use owner/repo or a GitHub repository URL without credentials or extra paths.")
        : t("GitHub 주소를 붙여넣으면 owner/repo로 변환합니다.", "Paste a GitHub URL to convert it to owner/repo.")}>
        <input name="repo" placeholder="owner/repo" autoComplete="off" value={repo} required={publish} aria-invalid={repoName === null}
          onChange={e => setRepo(e.target.value)} onBlur={() => { if (repoName !== null) setRepo(repoName); }} />
      </Field>
      <Field label={t("기본 브랜치", "Base branch")} hint={publish ? t("origin/ 없이 main처럼 입력하세요.", "Use a name like main without origin/.") : undefined}>
        <input name="base" placeholder={publish ? "main" : "HEAD"} value={base} required={publish} onChange={e => setBase(e.target.value)} />
      </Field>
    </div>
    {masked && <div className="remove-test"><CheckField label={worktree ? t("가려진 테스트 명령 전체 교체", "Replace masked test command")
      : t("가려진 테스트 명령 삭제", "Remove masked test command")}
      checked={replaceTest} set={setReplaceTest} hint={worktree
        ? t("기본적으로 원본을 유지합니다. 교체 시 비밀 정보를 제외하고 명령과 인수를 다시 입력하세요. 비워 두면 삭제됩니다.",
          "Keep the original by default. To replace it, enter the full command without secrets. Leaving it empty removes it.")
        : t("워크트리 격리를 끄려면 테스트 명령 삭제를 확인하세요.", "Confirm removal of the test command to disable worktree isolation.")} /></div>}
    {worktree && !keepTest && <fieldset className="stack small">
      <legend>{t("테스트 명령", "Test command")}</legend>
      <small>{t("실행 파일과 각 인수를 따로 입력하세요. 셸 문법은 해석되지 않습니다.", "Enter the executable and each argument separately. No shell expansion.")}</small>
      {masked && test.some(hasRedaction) && <small role="alert">
        {t("가림 표시가 포함된 명령은 저장할 수 없습니다.", "Remove the redaction marker from the replacement.")}
      </small>}
      {test.map((arg, i) => <div key={i} className="row">
        <input name={"test_" + i} className="mono" required={i === 0} value={arg} placeholder={i === 0 ? "go" : i === 1 ? "test" : "./..."}
          aria-label={i === 0 ? t("실행 파일", "Executable") : t(`인수 ${i}`, `Argument ${i}`)}
          onChange={e => setTest(test.with(i, e.target.value))} />
        <IconButton icon={X} label={t("항목 제거", "Remove field")} onClick={() => setTest(test.filter((_, index) => index !== i))} />
      </div>)}
      <button name="add_command" className="btn small self" type="button" onClick={() => setTest([...test, ""])}><Plus size={14} />
        {test.length ? t("인수 추가", "Add argument") : t("명령 추가", "Add command")}
      </button>
    </fieldset>}
    {worktree && <>
      <CheckField label={t("PR 자동 생성", "Create pull requests automatically")} hint={t("저장소와 기본 브랜치, 테스트 명령이 필요합니다.", "Requires a repository, base branch and test command.")}
        checked={autoPR} set={checked => { setAutoPR(checked); if (!checked) setAutoMerge(false); }} />
      <div className="project-policy stack small">
        <CheckField label={t("병합 권한 (Auto-merge)", "Merge permission (Auto-merge)")} checked={autoMerge} set={setAutoMerge} disabled={!autoPR}
          hint={t("GitHub 감시와 작업 파이프라인이 병합할 수 있는 유일한 허가입니다. 자동 PR 게시와 이름이 지정된 필수 검사가 필요하며, 끄면 PR까지만 만듭니다.",
            "The only merge authorization for tasks and the GitHub watch. Requires automatic PR creation and named required checks; when off, work stops at the PR.")} />
        {!autoPR && <div className="notice" role="status">{t("병합 권한을 켜려면 자동 PR 게시를 먼저 켜세요.", "Turn on automatic PR creation before granting merge permission.")}</div>}
      </div>
      {autoPR && <Field label={t("필수 CI 검사 (한 줄에 하나)", "Required CI checks (one per line)")}>
        <textarea name="checks" required={autoMerge} rows={2} value={checks} onChange={e => setChecks(e.target.value)} />
      </Field>}
    </>}
    {!!workers.length && <details className="advanced">
      <summary>{t("원격 워커 경로", "Remote worker paths")}</summary>
      <div className="stack">
        <small>{t("원격 워커 루트 기준 상대 경로를 입력하세요. 절대 경로로 등록한 프로젝트는 명시적으로 매핑한 워커만 원격 실행할 수 있습니다.", "Use paths relative to the remote root. An absolute project path needs an explicit mapping for each remote worker.")}</small>
        {workers.map(w => <Field key={w.id} label={w.name}><input value={paths[w.id] ?? ""} onChange={e => setPaths({ ...paths, [w.id]: e.target.value })} /></Field>)}
      </div>
    </details>}
  </EditorDialog>;
}

function WorkerEditor({ worker }: { worker?: Worker }) {
  const { t } = useLocale();
  const { all } = useDashboard();
  const [name, setName] = useState(worker?.name ?? "");
  const [host, setHost] = useState(worker?.host ?? "");
  const [root, setRoot] = useState(worker?.root ?? "");
  const [slots, setSlots] = useState(String(worker?.slots ?? 1));
  const [weight, setWeight] = useState(String(worker?.weight ?? 1));
  const [projects, setProjects] = useState<string[]>(worker?.projects ?? []);
  return <EditorDialog title={worker ? t("워커 설정", "Worker settings") : t("SSH 워커 추가", "Add SSH worker")} submit={worker ? t("변경 저장", "Save changes") : t("워커 추가", "Add worker")}
    disabled={!worker && (!name.trim() || !host.trim() || !root.trim())} save={async () => {
      if (worker) await request(resource("workers", worker.id), "PATCH", changes(worker, { slots: Number(slots), weight: Number(weight), projects }));
      else await request("workers", "POST", {
        name: name.trim(), host: host.trim(), root: root.trim(), slots: Number(slots), weight: Number(weight), projects,
      });
    }}>
    {!worker && <><Field label={t("워커 이름", "Worker name")}><input required data-focus value={name} onChange={e => setName(e.target.value)} /></Field>
    <Field label={t("SSH 대상", "SSH target")}
      hint={t("허브에 구성한 호스트를 입력하세요. 비밀번호나 키는 입력하지 마세요.", "Use a host configured on the hub. Do not enter a password or key.")}>
      <input required className="mono" value={host} onChange={e => setHost(e.target.value)} placeholder="user@host" />
    </Field>
    <Field label={t("워커 루트 경로", "Worker root path")}>
      <input required className="mono" value={root} onChange={e => setRoot(e.target.value)} placeholder="/srv/projects" />
    </Field></>}
    <div className="form-grid">
      <Field label={t("최대 동시 세션", "Concurrent sessions")}
        hint={t(`모든 워커에 허브 전체 한도 ${all.settings.max_agents}개가 적용됩니다.`,
          `All workers share a hub limit of ${all.settings.max_agents}.`)}>
        <input type="number" min={1} max={32} required value={slots} onChange={e => setSlots(e.target.value)} />
      </Field>
      <Field label={t("가중치", "Weight")}>
        <input type="number" min={1} max={100} required value={weight} onChange={e => setWeight(e.target.value)} />
      </Field>
    </div>
    <fieldset><legend>{t("허용 프로젝트", "Allowed projects")}</legend>
      <small>{t("선택하지 않으면 향후 추가되는 프로젝트를 포함해 모두 허용합니다.", "An empty selection allows all current and future projects.")}</small>
      <div className="choice-list">
        {all.projects.map(p => <CheckField key={p.id} label={p.name} checked={projects.includes(p.id)} set={() => setProjects(toggle(projects, p.id))} />)}
      </div>
    </fieldset>
  </EditorDialog>;
}

function ScheduleEditor({ project: suggested }: Extract<Editor, { kind: "schedule" }>) {
  const { t } = useLocale();
  const { all, project, select } = useDashboard();
  const [name, setName] = useState("");
  const [projectId, setProject] = useState(suggested ?? (project || (all.projects.length === 1 ? all.projects[0].id : "")));
  const [prompt, setPrompt] = useState("");
  const [cron, setCron] = useState("");
  const [enabled, setEnabled] = useState(false);
  return <EditorDialog title={t("일정 추가", "New schedule")} submit={t("일정 저장", "Save schedule")}
    disabled={!projectId || !name.trim() || !prompt.trim() || cron.trim().split(/\s+/).length !== 5}
    save={async () => {
      await request("schedules", "POST", { name: name.trim(), project_id: projectId, prompt: prompt.trim(), cron: cron.trim(), enabled });
      if (project && project !== projectId) select(projectId);
    }}>
    <Field label={t("일정 이름", "Schedule name")}><input data-focus required value={name} onChange={e => setName(e.target.value)} /></Field>
    <ProjectPicker value={projectId} set={setProject} />
    <Field label={t("실행 주기 (UTC)", "Cron expression (UTC)")}
      hint={t("분 · 시 · 일 · 월 · 요일. 0 9 * * 1-5 는 평일 09:00 UTC에 실행합니다.", "Minute · hour · day · month · weekday. 0 9 * * 1-5 runs weekdays at 09:00 UTC.")}>
      <input className="mono" required placeholder="0 9 * * 1-5" value={cron} onChange={e => setCron(e.target.value)} />
    </Field>
    <Field label={t("작업 지시", "Instructions")}><textarea required rows={4} value={prompt} onChange={e => setPrompt(e.target.value)} /></Field>
    <CheckField label={t("저장 시 일정 활성화", "Enable on save")} checked={enabled} set={setEnabled}
      hint={t("예약된 작업은 모델 사용 비용을 발생시킬 수 있습니다.", "Scheduled tasks can incur model costs.")} />
  </EditorDialog>;
}

function ModelEditor({ item }: { item: Extract<Editor, { kind: "model" | "role" }> }) {
  const { t, term } = useLocale();
  const { all, projects } = useDashboard();
  const session = item.kind === "model" ? item.session : undefined;
  const allowed = session && projects.get(session.project_id)?.allowed_models;
  const live = session && ["running", "waiting"].includes(session.status);
  const agent = session && all.agents.find(a => a.task_id === session.task_id && a.session_id === session.id);
  const requested = agent?.thinking;
  const retired = !!session && !agent;
  const role = item.kind === "role" ? item.role : "";
  const policy: Policy | undefined = all.settings.roles?.[role];
  const [model, setModel] = useState(session?.model ?? policy?.model ?? "");
  const [initialThinking] = useState(requested ?? session?.thinking ?? policy?.thinking ?? "");
  const [thinking, setThinking] = useState(initialThinking);
  const [failover, setFailover] = useState((policy?.failover ?? []).join("\n"));
  return <EditorDialog title={session ? t("세션 모델 변경", "Change session model") : term(role) + " · " + term("model")}
    disabled={retired || !!(allowed?.length && model && !allowed.includes(model))}
    submit={t("변경 저장", "Save changes")} save={async () => {
      const payload = { model: model.trim(), thinking };
      if (session) {
        // Sending an explicit model pins it, even when it was the last automatic pick.
        const update = payload.model === session.model && thinking !== initialThinking ? { thinking } :
          thinking === initialThinking ? { model: payload.model } : payload;
        await request(resource("sessions", session.id), "PATCH", update);
      } else await request("settings", "PATCH", { roles: { ...all.settings.roles, [role]: { ...payload, failover: lines(failover) } } });
    }}>
    {retired ? <p className="notice" role="status">{t("이 세션은 종료되었습니다. 다음 세션에서 모델을 변경하세요.",
      "This session has ended. Change the model in the next session.")}</p> :
      session && <small>{t("다음 턴부터 적용됩니다.", "Applies from the next turn.")}</small>}
    <div className="form-grid">
      <ModelFields persistent={session && projects.get(session.project_id)?.persistent} allowed={allowed} assignedWorker={session?.worker_id} live={live} model={model} setModel={setModel} thinking={thinking} setThinking={setThinking} />
    </div>
    {!session && <Field label={t("대체 모델", "Failover models")} hint={t("공급자/모델 ID를 우선순위 순으로 한 줄에 하나씩 최대 8개 입력하세요.", "One provider/model ID per line in priority order, up to eight.")}>
      <textarea className="mono" rows={4} value={failover} onChange={e => setFailover(e.target.value)} />
    </Field>}
  </EditorDialog>;
}

export function EditDialog({ item }: { item: Editor }) {
  const { t } = useLocale();
  switch (item.kind) {
    case "project": return <ProjectEditor project={item.project} />;
    case "task": return <TaskEditor {...item} />;
    case "worker": return <WorkerEditor worker={item.worker} />;
    case "schedule": return <ScheduleEditor {...item} />;
    case "role":
    case "model": return <ModelEditor item={item} />;
    case "confirm": return <EditorDialog title={item.title} submit={item.label} save={item.action}
      compact danger={item.danger} message={t("요청을 처리했습니다.", "Request completed.")}>
      <p className="confirm-body">{item.body}</p>
    </EditorDialog>;
  }
}
