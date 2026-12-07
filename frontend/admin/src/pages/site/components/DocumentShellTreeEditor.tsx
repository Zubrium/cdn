import { useMemo, useState, type Dispatch, type ReactNode, type SetStateAction } from "react";
import { ArrowDown, ArrowUp, Code2, FileImage, FilePlus2, FileText, LockKeyhole, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input, Label, Textarea } from "@/components/ui/input";
import { MediaPickerDialog } from "@/domains/media/MediaPickerDialog";
import type { MediaAccept } from "@/domains/media/media-acceptance";
import { documentShellSchema } from "@/domains/site/document-shell-schema";
import { appendBodyNode, moveItem, removeBodyNode, replaceBodyNode } from "@/domains/site/document-shell-tree";
import type { Media, SiteDocumentShell, SiteDocumentShellBodyNode, SiteDocumentShellHeadNode } from "@/types";

const editableTags = ["a", "abbr", "address", "article", "aside", "b", "blockquote", "caption", "cite", "code", "dd", "del", "details", "div", "dl", "dt", "em", "figcaption", "figure", "footer", "header", "h1", "h2", "h3", "h4", "h5", "h6", "i", "kbd", "li", "mark", "nav", "ol", "p", "pre", "q", "s", "section", "small", "span", "strong", "sub", "summary", "sup", "table", "tbody", "td", "th", "thead", "time", "tr", "u", "ul"];
const voidTags = new Set(["br", "hr"]);

type Selection = { zone: "head"; index: number } | { zone: "body"; path: number[] } | null;
type PickerTarget =
  | { zone: "head"; index: number; kind: "stylesheet" | "script" | "icon" }
  | { zone: "head-new"; kind: "stylesheet" | "script" | "icon" }
  | { zone: "body"; path: number[] }
  | { zone: "body-new"; parentPath: number[] | null }
  | null;

function bodyNodeAt(nodes: readonly SiteDocumentShellBodyNode[], path: readonly number[]): SiteDocumentShellBodyNode | undefined {
  const [index, ...rest] = path;
  const node = nodes[index];
  if (!node || rest.length === 0) return node;
  return node.kind === "element" ? bodyNodeAt(node.children ?? [], rest) : undefined;
}

function nodeLabel(node: SiteDocumentShellBodyNode): string {
  switch (node.kind) {
    case "element": return `<${node.tag}>`;
    case "text": return `Текст: ${node.text.slice(0, 60)}`;
    case "image": return `Изображение: ${node.alt || "без описания"}`;
    case "main_placements": return "Фичи страницы — внутри main";
    case "outside_placements": return "Фичи вне main";
  }
}

function headLabel(node: SiteDocumentShellHeadNode): string {
  switch (node.kind) {
    case "seo": return "SEO страницы — системный блок";
    case "meta": return node.name ? `meta name=${node.name}` : `meta property=${node.property}`;
    case "stylesheet": return `Таблица стилей · ${node.file_id.slice(0, 8)}`;
    case "script": return `Проверенный script · ${node.file_id.slice(0, 8)}`;
    case "icon": return `Иконка · ${node.file_id.slice(0, 8)}`;
  }
}

function structureLines(nodes: readonly SiteDocumentShellBodyNode[], depth = 0): string[] {
  const pad = "  ".repeat(depth);
  return nodes.flatMap((node) => {
    if (node.kind === "element") return [`${pad}<${node.tag}>`, ...structureLines(node.children ?? [], depth + 1), `${pad}</${node.tag}>`];
    if (node.kind === "text") return [`${pad}${JSON.stringify(node.text)}`];
    if (node.kind === "image") return [`${pad}<img alt=${JSON.stringify(node.alt)} file=${node.file_id.slice(0, 8)}>`];
    return [`${pad}⟦${node.kind === "main_placements" ? "main placements" : "outside placements"}⟧`];
  });
}

function selectedFileIDs(configuration: SiteDocumentShell, target: PickerTarget): string[] {
  if (!target) return [];
  if (target.zone === "head") {
    const node = configuration.head[target.index];
    return node && node.kind !== "seo" && node.kind !== "meta" ? [node.file_id] : [];
  }
  if (target.zone === "body") {
    const node = bodyNodeAt(configuration.body, target.path);
    return node?.kind === "image" ? [node.file_id] : [];
  }
  return [];
}

function BodyStructure({
  nodes, selectedPath, disabled, onSelect, onMove, onRemove,
}: {
  nodes: SiteDocumentShellBodyNode[];
  selectedPath: number[];
  disabled: boolean;
  onSelect: (path: number[]) => void;
  onMove: (parentPath: number[] | null, index: number, direction: -1 | 1) => void;
  onRemove: (path: number[]) => void;
}) {
  const render = (items: SiteDocumentShellBodyNode[], parentPath: number[] = []): ReactNode => <ol aria-label={parentPath.length === 0 ? "Структура body" : undefined} className="space-y-2">
    {items.map((node, index) => {
      const path = [...parentPath, index];
      const selected = path.length === selectedPath.length && path.every((value, i) => value === selectedPath[i]);
      const protectedNode = node.kind === "main_placements" || node.kind === "outside_placements";
      return <li key={path.join(".")} className="rounded-lg border border-border bg-card p-3">
        <div className="flex flex-wrap items-center gap-2">
          <button type="button" aria-pressed={selected} onClick={() => onSelect(path)} className="min-h-10 min-w-0 flex-1 rounded px-2 text-left text-sm font-medium hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">{nodeLabel(node)}</button>
          <Button type="button" variant="ghost" size="icon" aria-label={`Переместить ${nodeLabel(node)} вверх`} disabled={disabled || index === 0} onClick={() => onMove(parentPath.length ? parentPath : null, index, -1)}><ArrowUp aria-hidden="true" /></Button>
          <Button type="button" variant="ghost" size="icon" aria-label={`Переместить ${nodeLabel(node)} вниз`} disabled={disabled || index === items.length - 1} onClick={() => onMove(parentPath.length ? parentPath : null, index, 1)}><ArrowDown aria-hidden="true" /></Button>
          <Button type="button" variant="ghost" size="icon" aria-label={`Удалить ${nodeLabel(node)}`} disabled={disabled || protectedNode} onClick={() => onRemove(path)}><Trash2 aria-hidden="true" /></Button>
        </div>
        {node.kind === "element" && node.children && node.children.length > 0 && <div className="ml-4 mt-2 border-l border-border pl-3">{render(node.children, path)}</div>}
      </li>;
    })}
  </ol>;
  return render(nodes);
}

function HeadStructure({
  nodes, selectedIndex, disabled, onSelect, onMove, onRemove,
}: {
  nodes: SiteDocumentShellHeadNode[];
  selectedIndex?: number;
  disabled: boolean;
  onSelect: (index: number) => void;
  onMove: (index: number, direction: -1 | 1) => void;
  onRemove: (index: number) => void;
}) {
  return <ol aria-label="Порядок элементов head" className="space-y-2">
    {nodes.map((node, index) => <li key={`${node.kind}-${index}`} className="rounded-lg border border-border bg-card p-3">
      <div className="flex items-center gap-2">
        <button type="button" aria-pressed={selectedIndex === index} onClick={() => onSelect(index)} className="min-h-10 min-w-0 flex-1 rounded px-2 text-left text-sm font-medium hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring">{headLabel(node)}</button>
        {node.kind === "seo" && <span className="inline-flex items-center gap-1 text-xs text-muted-foreground"><LockKeyhole className="size-3.5" aria-hidden="true" />Системный</span>}
        <Button type="button" variant="ghost" size="icon" aria-label={`Переместить head-элемент ${index + 1} вверх`} disabled={disabled || index === 0} onClick={() => onMove(index, -1)}><ArrowUp aria-hidden="true" /></Button>
        <Button type="button" variant="ghost" size="icon" aria-label={`Переместить head-элемент ${index + 1} вниз`} disabled={disabled || index === nodes.length - 1} onClick={() => onMove(index, 1)}><ArrowDown aria-hidden="true" /></Button>
        <Button type="button" variant="ghost" size="icon" aria-label={`Удалить head-элемент ${index + 1}`} disabled={disabled || node.kind === "seo"} onClick={() => onRemove(index)}><Trash2 aria-hidden="true" /></Button>
      </div>
    </li>)}
  </ol>;
}

function HeadInspector({ node, disabled, onChange, onPick }: { node: SiteDocumentShellHeadNode; disabled: boolean; onChange: (node: SiteDocumentShellHeadNode) => void; onPick: () => void }) {
  if (node.kind === "seo") return <div className="rounded-md border border-border bg-muted/40 p-3 text-sm"><p className="font-medium">SEO страницы</p><p className="mt-1 text-muted-foreground">На этой позиции система вставит title, description, robots и Open Graph из настроек конкретной страницы.</p></div>;
  if (node.kind === "meta") return <div className="space-y-3">
    <label className="block space-y-1"><span className="text-sm font-medium">Тип ключа</span><select className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" value={node.name !== undefined ? "name" : "property"} disabled={disabled} onChange={(event) => onChange(event.target.value === "name" ? { kind: "meta", name: "theme-color", content: node.content } : { kind: "meta", property: "og:site_name", content: node.content })}><option value="name">name</option><option value="property">property</option></select></label>
    {node.name !== undefined ? <Label>name<Input disabled={disabled} value={node.name} maxLength={64} onChange={(event) => onChange({ ...node, name: event.target.value })} /></Label> : <Label>property<Input disabled={disabled} value={node.property ?? ""} maxLength={128} onChange={(event) => onChange({ ...node, property: event.target.value })} /></Label>}
    <Label>content<Input disabled={disabled} value={node.content} maxLength={2048} onChange={(event) => onChange({ ...node, content: event.target.value })} /></Label>
  </div>;
  return <div className="space-y-3"><div className="rounded-md border border-border bg-muted/40 p-3"><p className="text-sm font-medium">Файл Core</p><code className="mt-1 block break-all text-xs text-muted-foreground">{node.file_id}</code></div>{node.kind === "icon" && <Label>Текстовая альтернатива<Input disabled={disabled} value={node.alt} maxLength={512} onChange={(event) => onChange({ ...node, alt: event.target.value })} /></Label>}<Button type="button" variant="outline" disabled={disabled} onClick={onPick}>Выбрать другой файл</Button></div>;
}

function BodyInspector({ node, disabled, onChange, onPick, onAddChild }: { node: SiteDocumentShellBodyNode; disabled: boolean; onChange: (node: SiteDocumentShellBodyNode) => void; onPick: () => void; onAddChild: () => void }) {
  if (node.kind === "text") return <Label>Текст<Textarea disabled={disabled} value={node.text} maxLength={65536} onChange={(event) => onChange({ ...node, text: event.target.value })} /></Label>;
  if (node.kind === "image") return <div className="space-y-3"><Label>Alt-текст<Input disabled={disabled} value={node.alt} maxLength={1024} onChange={(event) => onChange({ ...node, alt: event.target.value })} /></Label><code className="block break-all text-xs text-muted-foreground">{node.file_id}</code><Button type="button" variant="outline" disabled={disabled} onClick={onPick}>Выбрать другое изображение</Button></div>;
  if (node.kind !== "element") return <div className="rounded-md border border-border bg-muted/40 p-3 text-sm"><p className="font-medium">Системный marker</p><p className="mt-1 text-muted-foreground">Блок сохраняет место и область вывода feature placements.</p></div>;
  const attributes = node.attributes ?? {};
  const setAttribute = (key: string, value: string) => {
    const next = { ...attributes };
    if (value) next[key] = value; else delete next[key];
    onChange({ ...node, attributes: Object.keys(next).length ? next : undefined });
  };
  const changeTag = (tag: string) => {
    const next = { ...attributes };
    if (tag !== "a") delete next.href;
    if (tag !== "time") delete next.datetime;
    if (tag !== "ol") delete next.start;
    if (tag !== "td" && tag !== "th") { delete next.colspan; delete next.rowspan; }
    if (tag !== "th") delete next.scope;
    onChange({ ...node, tag, attributes: Object.keys(next).length ? next : undefined });
  };
  return <div className="space-y-3">
    <label className="block space-y-1"><span className="text-sm font-medium">HTML-элемент</span><select className="h-11 w-full rounded-md border border-input bg-background px-3 text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring" value={node.tag} disabled={disabled || node.tag === "main"} onChange={(event) => changeTag(event.target.value)}>{node.tag === "main" && <option value="main">main · системный</option>}{editableTags.map((tag) => <option key={tag} value={tag}>{tag}</option>)}</select></label>
    {(["class", "id", "title", "role", "aria-label", "lang", "dir"] as const).map((key) => <Label key={key}>{key}<Input disabled={disabled || node.tag === "main" && key === "id"} value={attributes[key] ?? ""} onChange={(event) => setAttribute(key, event.target.value)} /></Label>)}
    {node.tag === "a" && <Label>href<Input disabled={disabled} value={attributes.href ?? ""} placeholder="/раздел или #якорь" onChange={(event) => setAttribute("href", event.target.value)} /></Label>}
    {node.tag === "time" && <Label>datetime<Input disabled={disabled} value={attributes.datetime ?? ""} onChange={(event) => setAttribute("datetime", event.target.value)} /></Label>}
    {node.tag !== "main" && !voidTags.has(node.tag) && <Button type="button" variant="outline" disabled={disabled} onClick={onAddChild}><Plus aria-hidden="true" />Добавить дочерний блок</Button>}
  </div>;
}

export function DocumentShellTreeEditor({
  configuration, onChange, disabled = false,
}: {
  configuration: SiteDocumentShell;
  onChange: Dispatch<SetStateAction<SiteDocumentShell>>;
  disabled?: boolean;
}) {
  const [selection, setSelection] = useState<Selection>(null);
  const [pickerTarget, setPickerTarget] = useState<PickerTarget>(null);
  const validation = useMemo(() => documentShellSchema.safeParse(configuration), [configuration]);
  const selectedHead = selection?.zone === "head" ? configuration.head[selection.index] : undefined;
  const selectedBody = selection?.zone === "body" ? bodyNodeAt(configuration.body, selection.path) : undefined;
  const updateHead = (index: number, node: SiteDocumentShellHeadNode) => onChange((previous) => ({ ...previous, head: previous.head.map((item, itemIndex) => itemIndex === index ? node : item) }));
  const updateBody = (path: number[], node: SiteDocumentShellBodyNode) => onChange((previous) => ({ ...previous, body: replaceBodyNode(previous.body, path, node) }));
  const appendBody = (node: SiteDocumentShellBodyNode, parentPath: number[] | null) => {
    const body = appendBodyNode(configuration.body, parentPath, node);
    const insertedPath = parentPath
      ? [...parentPath, (bodyNodeAt(body, parentPath) as Extract<SiteDocumentShellBodyNode, { kind: "element" }>).children!.length - 1]
      : [body.length - 1];
    onChange((previous) => ({ ...previous, body: appendBodyNode(previous.body, parentPath, node) }));
    setSelection({ zone: "body", path: insertedPath });
  };
  const moveHead = (index: number, direction: -1 | 1) => {
    onChange((previous) => ({ ...previous, head: moveItem(previous.head, index, direction) }));
    setSelection(null);
  };
  const moveBody = (parentPath: number[] | null, index: number, direction: -1 | 1) => {
    onChange((previous) => {
      const parent = parentPath ? bodyNodeAt(previous.body, parentPath) : undefined;
      if (parentPath && parent?.kind !== "element") return previous;
      const siblings = parentPath && parent?.kind === "element" ? parent.children ?? [] : previous.body;
      const reordered = moveItem(siblings, index, direction);
      return { ...previous, body: parentPath && parent?.kind === "element"
        ? replaceBodyNode(previous.body, parentPath, { ...parent, children: reordered })
        : reordered };
    });
    setSelection(null);
  };
  const openNewHeadAsset = (kind: "stylesheet" | "script" | "icon") => setPickerTarget({ zone: "head-new", kind });
  const mediaAccept: MediaAccept = pickerTarget?.zone === "head" || pickerTarget?.zone === "head-new"
    ? pickerTarget.kind === "icon" ? "image" : pickerTarget.kind
    : "image";
  const onMediaSelect = (items: Media[]) => {
    const media = items[0];
    if (!media || !pickerTarget) return;
    if (pickerTarget.zone === "head-new") {
      const index = configuration.head.length;
      const node: SiteDocumentShellHeadNode = pickerTarget.kind === "icon"
        ? { kind: "icon", file_id: media.id, alt: "Иконка сайта" }
        : { kind: pickerTarget.kind, file_id: media.id };
      onChange((previous) => ({ ...previous, head: [...previous.head, node] }));
      setSelection({ zone: "head", index });
    } else if (pickerTarget.zone === "head") {
      const { index } = pickerTarget;
      onChange((previous) => ({ ...previous, head: previous.head.map((node, nodeIndex) => nodeIndex === index && node.kind !== "seo" && node.kind !== "meta" ? { ...node, file_id: media.id } : node) }));
    } else if (pickerTarget.zone === "body") {
      const node = bodyNodeAt(configuration.body, pickerTarget.path);
      if (node?.kind === "image") updateBody(pickerTarget.path, { ...node, file_id: media.id });
    } else {
      appendBody({ kind: "image", file_id: media.id, alt: "Изображение" }, pickerTarget.parentPath);
    }
    setPickerTarget(null);
  };
  const canEdit = !disabled;

  return <>
    <div className="grid gap-4 xl:grid-cols-[minmax(0,1.15fr)_minmax(20rem,0.85fr)]">
      <section className="min-w-0 space-y-4" aria-label="Структура документа">
        <div className="rounded-xl border border-border bg-card p-4 sm:p-5">
          <div className="mb-4 flex flex-wrap items-start justify-between gap-3"><div><h2 className="text-base font-semibold">Head</h2><p className="mt-1 text-sm text-muted-foreground">Порядок тегов сохраняется. Системные charset, viewport, SEO и runtime остаются под управлением сайта.</p></div>
            {canEdit && <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => { const index = configuration.head.length; onChange((previous) => ({ ...previous, head: [...previous.head, { kind: "meta", name: "theme-color", content: "#ffffff" }] })); setSelection({ zone: "head", index }); }}><Plus aria-hidden="true" />Meta</Button>
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => openNewHeadAsset("stylesheet")}><FilePlus2 aria-hidden="true" />CSS</Button>
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => openNewHeadAsset("script")}><Code2 aria-hidden="true" />Script</Button>
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => openNewHeadAsset("icon")}><FileImage aria-hidden="true" />Иконка</Button>
            </div>}
          </div>
          <HeadStructure nodes={configuration.head} selectedIndex={selection?.zone === "head" ? selection.index : undefined} disabled={disabled} onSelect={(index) => setSelection({ zone: "head", index })} onMove={moveHead} onRemove={(index) => { onChange((previous) => ({ ...previous, head: previous.head.filter((_, itemIndex) => itemIndex !== index) })); setSelection(null); }} />
        </div>
        <div className="rounded-xl border border-border bg-card p-4 sm:p-5">
          <div className="mb-4 flex flex-wrap items-start justify-between gap-3"><div><h2 className="text-base font-semibold">Body</h2><p className="mt-1 text-sm text-muted-foreground">Собирайте структуру из семантических HTML-блоков и медиа. Feature placements остаются системными маркерами.</p></div>
            {canEdit && <div className="flex flex-wrap gap-2">
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => appendBody({ kind: "element", tag: "section", children: [] }, selection?.zone === "body" && bodyNodeAt(configuration.body, selection.path)?.kind === "element" ? selection.path : null)}><Plus aria-hidden="true" />Блок section</Button>
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => appendBody({ kind: "text", text: "Новый текст" }, selection?.zone === "body" && bodyNodeAt(configuration.body, selection.path)?.kind === "element" ? selection.path : null)}><FileText aria-hidden="true" />Текст</Button>
              <Button type="button" variant="outline" size="sm" disabled={disabled} onClick={() => setPickerTarget({ zone: "body-new", parentPath: selection?.zone === "body" && bodyNodeAt(configuration.body, selection.path)?.kind === "element" ? selection.path : null })}><FileImage aria-hidden="true" />Изображение</Button>
            </div>}
          </div>
          <BodyStructure nodes={configuration.body} selectedPath={selection?.zone === "body" ? selection.path : []} disabled={disabled} onSelect={(path) => setSelection({ zone: "body", path })} onMove={moveBody} onRemove={(path) => { onChange((previous) => ({ ...previous, body: removeBodyNode(previous.body, path) })); setSelection(null); }} />
        </div>
      </section>
      <aside className="min-w-0 space-y-4" aria-label="Настройки и предпросмотр">
        <section className="rounded-xl border border-border bg-card p-4 sm:p-5"><h2 className="mb-4 text-base font-semibold">Выбранный элемент</h2>
          {!selection && <p className="text-sm text-muted-foreground">Выберите head-тег или body-узел слева.</p>}
          {selectedHead && <HeadInspector node={selectedHead} disabled={disabled} onChange={(node) => selection?.zone === "head" && updateHead(selection.index, node)} onPick={() => { if (selection?.zone === "head" && selectedHead.kind !== "seo" && selectedHead.kind !== "meta") setPickerTarget({ zone: "head", index: selection.index, kind: selectedHead.kind }); }} />}
          {selectedBody && <BodyInspector node={selectedBody} disabled={disabled} onChange={(node) => selection?.zone === "body" && updateBody(selection.path, node)} onPick={() => selection?.zone === "body" && setPickerTarget({ zone: "body", path: selection.path })} onAddChild={() => selection?.zone === "body" && appendBody({ kind: "element", tag: "p", children: [] }, selection.path)} />}
        </section>
        <section className="rounded-xl border border-border bg-card p-4 sm:p-5"><h2 className="flex items-center gap-2 text-base font-semibold"><Code2 className="size-4" aria-hidden="true" />Предпросмотр структуры</h2><p className="mt-1 text-xs text-muted-foreground">Показывает форму документа; выбранные scripts и styles не исполняются здесь.</p>
          <div className="mt-3 space-y-3"><div><h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Head</h3><ul className="space-y-1 text-xs">{configuration.head.map((node, index) => <li key={`${node.kind}-preview-${index}`}><code>{headLabel(node)}</code></li>)}</ul></div>
            <div><h3 className="mb-1 text-xs font-semibold uppercase tracking-wide text-muted-foreground">Body</h3><pre className="max-h-80 overflow-auto rounded-md bg-muted/50 p-3 text-xs leading-5"><code>{structureLines(configuration.body).join("\n")}</code></pre></div>
          </div>
        </section>
        {!validation.success && <section role="alert" className="rounded-xl border border-destructive/35 bg-destructive/5 p-4 text-sm text-destructive"><h2 className="font-semibold">Структура не готова к сохранению</h2><ul className="mt-2 list-disc space-y-1 pl-5">{[...new Set(validation.error.issues.map((issue) => issue.message))].map((error) => <li key={error}>{error}</li>)}</ul></section>}
      </aside>
    </div>
    <MediaPickerDialog open={pickerTarget !== null} onClose={() => setPickerTarget(null)} accept={mediaAccept} title={pickerTarget?.zone === "head" || pickerTarget?.zone === "head-new" ? pickerTarget.kind === "stylesheet" ? "Выбрать таблицу стилей" : pickerTarget.kind === "script" ? "Выбрать проверенный script asset" : "Выбрать иконку сайта" : "Выбрать изображение оболочки"} initialSelected={selectedFileIDs(configuration, pickerTarget)} onSelect={onMediaSelect} />
  </>;
}
