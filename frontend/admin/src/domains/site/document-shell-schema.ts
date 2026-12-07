import { z } from "zod";

const assetID = z.string().uuid();
const seo = z.object({ kind: z.literal("seo") }).strict();
const meta = z.object({
  kind: z.literal("meta"),
  name: z.string().regex(/^[A-Za-z][A-Za-z0-9_.:-]{0,63}$/).optional(),
  property: z.string().regex(/^[A-Za-z][A-Za-z0-9_.:-]{0,127}$/).optional(),
  content: z.string().min(1).max(2048).refine((value) => !hasInvalidTextControl(value)),
}).strict().superRefine((node, context) => {
  if ((node.name === undefined) === (node.property === undefined)) {
    context.addIssue({ code: z.ZodIssueCode.custom, message: "Укажите ровно одно поле: name или property." });
  }
  const name = node.name?.toLowerCase();
  const property = node.property?.toLowerCase();
  if (["charset", "viewport", "description", "robots", "content-security-policy", "refresh"].includes(name ?? "") ||
    ["og:", "twitter:", "csp"].some((reserved) => reserved === property || (reserved.endsWith(":") && property?.startsWith(reserved)))) {
    context.addIssue({ code: z.ZodIssueCode.custom, message: "Это поле принадлежит системной metadata или SEO страницы." });
  }
});

export const documentShellHeadNodeSchema = z.union([
  seo,
  meta,
  z.object({ kind: z.literal("stylesheet"), file_id: assetID }).strict(),
  z.object({ kind: z.literal("script"), file_id: assetID }).strict(),
  z.object({ kind: z.literal("icon"), file_id: assetID, alt: z.string().min(1).max(512).refine((value) => !hasInvalidTextControl(value)) }).strict(),
]);

const safeElements = new Set([
  "a", "abbr", "address", "article", "aside", "b", "blockquote", "br", "caption", "cite", "code", "dd", "del", "details", "div", "dl", "dt", "em", "figcaption", "figure", "footer", "header", "h1", "h2", "h3", "h4", "h5", "h6", "hr", "i", "kbd", "li", "main", "mark", "nav", "ol", "p", "pre", "q", "s", "section", "small", "span", "strong", "sub", "summary", "sup", "table", "tbody", "td", "th", "thead", "time", "tr", "u", "ul",
]);
const voidElements = new Set(["br", "hr"]);
const globalAttributes = new Set(["id", "class", "title", "role", "lang", "dir", "hidden", "tabindex"]);
const identifier = /^[A-Za-z][A-Za-z0-9_.:-]{0,127}$/;
function hasInvalidTextControl(value: string): boolean {
  return [...value].some((character) => {
    const code = character.codePointAt(0)!;
    return code === 0 || (code < 0x20 && code !== 0x09 && code !== 0x0a && code !== 0x0d) || code === 0x7f;
  });
}

function hasAttributeControl(value: string): boolean {
  return [...value].some((character) => {
    const code = character.codePointAt(0)!;
    return code < 0x20 || code === 0x7f;
  });
}
const validHref = (value: string): boolean => {
  if (!value || value.trim() !== value || value.startsWith("//") || /[\\\r\n\t]/.test(value)) return false;
  if (value.startsWith("#")) return value.length > 1 && !/[ <>"']/.test(value.slice(1));
  if (/^[A-Za-z][A-Za-z0-9+.-]*:/.test(value)) return false;
  if (value.startsWith("/")) return true;
  if (!value.split(/[?#]/, 1)[0]) return false;
  try {
    const parsed = new URL(value, "https://shell.invalid");
    return parsed.origin === "https://shell.invalid";
  } catch {
    return false;
  }
};

function safeAttributes(tag: string, attributes: Record<string, string> | undefined): boolean {
  if (!attributes || Object.keys(attributes).length > 24) return !attributes || Object.keys(attributes).length === 0;
  return Object.entries(attributes).every(([key, value]) => {
    const lower = key.toLowerCase();
    const isData = /^data-site-[a-z][a-z0-9-]{0,63}$/.test(key);
    const isAria = /^aria-[a-z][a-z0-9-]{0,63}$/.test(key);
    let allowed = globalAttributes.has(key) || isData || isAria;
    if (tag === "a" && key === "href") allowed = true;
    if (tag === "time" && key === "datetime") allowed = true;
    if (tag === "ol" && key === "start") allowed = true;
    if ((tag === "td" || tag === "th") && (key === "colspan" || key === "rowspan")) allowed = true;
    if (tag === "th" && key === "scope") allowed = true;
    if (!allowed || value.length > 2048 || hasAttributeControl(value) || lower === "style" || lower.startsWith("on") || /^(data-placement|data-lifecycle|data-feature|data-signal)/.test(lower)) return false;
    if (key === "id" && !identifier.test(value)) return false;
    if (key === "class" && !/^[A-Za-z0-9 _-]{1,512}$/.test(value)) return false;
    if (key === "dir" && !["ltr", "rtl", "auto"].includes(value)) return false;
    if (key === "hidden" && value !== "" && value !== "hidden") return false;
    if (key === "tabindex" && value !== "0" && value !== "-1") return false;
    if (key === "href" && !validHref(value)) return false;
    if (["colspan", "rowspan", "start"].includes(key) && (!/^[1-9][0-9]{0,4}$/.test(value))) return false;
    if (key === "scope" && !["row", "col", "rowgroup", "colgroup"].includes(value)) return false;
    return true;
  });
}

const bodyNodeSchema: z.ZodType<unknown> = z.lazy(() => z.union([
  z.object({ kind: z.literal("element"), tag: z.string().min(1), attributes: z.record(z.string()).optional(), children: z.array(bodyNodeSchema).optional() }).strict()
    .superRefine((node, context) => {
      if (!safeElements.has(node.tag) || (voidElements.has(node.tag) && (node.children?.length ?? 0) > 0) ||
        (node.tag === "main" && node.attributes?.id) || !safeAttributes(node.tag, node.attributes)) {
        context.addIssue({ code: z.ZodIssueCode.custom, message: "Недопустимый HTML-элемент или атрибут." });
      }
    }),
  z.object({ kind: z.literal("text"), text: z.string().min(1).max(65536).refine((value) => !hasInvalidTextControl(value)) }).strict(),
  z.object({ kind: z.literal("image"), file_id: assetID, alt: z.string().max(1024).refine((value) => !hasInvalidTextControl(value)), width: z.number().int().min(0).max(10000).optional(), height: z.number().int().min(0).max(10000).optional() }).strict()
    .refine((node) => (node.width === undefined) === (node.height === undefined)),
  z.object({ kind: z.literal("main_placements") }).strict(),
  z.object({ kind: z.literal("outside_placements") }).strict(),
]));

export const documentShellSchema = z.object({
  format_version: z.literal(1),
  head: z.array(documentShellHeadNodeSchema).min(1).max(64),
  body: z.array(bodyNodeSchema).min(1),
}).strict().superRefine((shell, context) => {
  const seoCount = shell.head.filter((node) => node.kind === "seo").length;
  if (seoCount !== 1) context.addIssue({ code: z.ZodIssueCode.custom, path: ["head"], message: "Нужен ровно один системный блок SEO." });
  const metadataKeys = new Set<string>();
  for (const [index, node] of shell.head.entries()) {
    if (node.kind !== "meta") continue;
    const key = `${node.name?.toLowerCase() ?? ""}|${node.property?.toLowerCase() ?? ""}`;
    if (metadataKeys.has(key)) context.addIssue({ code: z.ZodIssueCode.custom, path: ["head", index], message: "Повторяется meta-тег." });
    metadataKeys.add(key);
  }
  let nodeCount = 0;
  let mainCount = 0;
  let mainMarkers = 0;
  let outsideMarkers = 0;
  let mainInside = false;
  let outsideInside = false;
  const ids = new Set<string>();
  let oversized = false;
  const visit = (nodes: unknown[], depth: number, insideMain: boolean) => {
    if (depth > 32) oversized = true;
    for (const value of nodes) {
      if (!value || typeof value !== "object") continue;
      nodeCount += 1;
      const node = value as { kind?: string; tag?: string; attributes?: Record<string, string>; children?: unknown[] };
      if (node.kind === "main_placements") { mainMarkers += 1; mainInside = insideMain; }
      if (node.kind === "outside_placements") { outsideMarkers += 1; outsideInside = insideMain; }
      if (node.kind === "element") {
        if (node.tag === "main") mainCount += 1;
        const id = node.attributes?.id;
        if (id) {
          if (ids.has(id)) context.addIssue({ code: z.ZodIssueCode.custom, message: "ID элементов должны быть уникальны." });
          ids.add(id);
        }
        visit(node.children ?? [], depth + 1, insideMain || node.tag === "main");
      }
    }
    if (nodeCount > 512) oversized = true;
  };
  visit(shell.body as unknown[], 1, false);
  if (mainCount !== 1 || mainMarkers !== 1 || outsideMarkers !== 1 || !mainInside || outsideInside) {
    context.addIssue({ code: z.ZodIssueCode.custom, path: ["body"], message: "Нужны один <main> и оба системных блока размещений в правильных областях." });
  }
  if (oversized || new TextEncoder().encode(JSON.stringify(shell)).length > 64 * 1024) {
    context.addIssue({ code: z.ZodIssueCode.custom, message: "Структура оболочки превышает допустимый размер." });
  }
});

export const websiteDocumentShellSchema = z.object({
  draft_revision: z.number().int().safe().nonnegative(),
  draft_digest: z.string().regex(/^[a-f0-9]{64}$/i),
  published_revision: z.number().int().safe().nonnegative(),
  published_digest: z.string().regex(/^[a-f0-9]{64}$/i),
  configuration: documentShellSchema,
  updated_at: z.string().optional(),
}).strict().refine((value) => value.published_revision <= value.draft_revision, "Published revision cannot be ahead of draft");

const publicationTargetSchema = z.object({
  route_id: z.string().uuid(),
  locale: z.string().min(1).max(64),
  state: z.enum(["pending", "running", "built", "success", "failed"]),
  build_id: z.string().uuid().optional(),
  artifact_manifest_file_id: z.string().uuid().optional(),
  error_code: z.string().min(1).max(64).optional(),
}).strict();

export const websiteDocumentShellPublicationRunSchema = z.object({
  revision: z.number().int().safe().positive(),
  digest: z.string().regex(/^[a-f0-9]{64}$/),
  locale: z.string().min(1).max(64),
  run_id: z.union([z.string().uuid(), z.literal("")]),
  workflow_started: z.boolean(),
  state: z.enum(["starting", "pending", "running", "built", "success", "failed"]),
  error_code: z.string().min(1).max(64).optional(),
  targets: z.array(publicationTargetSchema).max(256),
}).strict().refine((run) => run.workflow_started ? run.run_id !== "" : true, "A started publication requires a run ID");

export const websiteDocumentShellPublicationSchema = z.object({
  revision: z.number().int().safe().positive(),
  digest: z.string().regex(/^[a-f0-9]{64}$/),
  runs: z.array(websiteDocumentShellPublicationRunSchema).max(256),
}).strict().refine((publication) => publication.runs.every((run) => run.revision === publication.revision && run.digest === publication.digest), "Publication runs must share their shell pin");

export const websiteDocumentShellPublicationAcceptedSchema = z.object({
  shell: websiteDocumentShellSchema,
  publication: websiteDocumentShellPublicationSchema,
}).strict();
