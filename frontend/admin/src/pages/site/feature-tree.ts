import type { FeatureBuild, FeaturePageConfig, FeatureTreePlacement, JsonObject, JsonValue } from "@/types";

export function treePlacement(build: FeatureBuild, parent = "", slot = "", id = crypto.randomUUID()): FeatureTreePlacement {
  return {
    id, parent_id: parent, slot,
    feature: { key: build.key, version: build.version, digest: build.digest },
    mode: parent ? build.manifest.composition.modes[0]! : "prerender",
    arguments: {}, bindings: {},
    policy: { insert_slots: [], argument_paths: [], binding_paths: [] },
  };
}

export function newFeaturePage(name: string, document: FeatureBuild): FeaturePageConfig {
  if (!document.manifest.composition.ui || !document.manifest.composition.document ||
      !document.manifest.composition.modes.includes("prerender")) throw new Error("Выберите фичу документа");
  return { format_version: 4, page: { id: "", name }, tree: { placements: [treePlacement(document)] } };
}

export function inheritedFeaturePage(name: string, parent: FeaturePageConfig, snapshotID: string, revision: number): FeaturePageConfig {
  return {
    format_version: 4, page: { id: "", name }, tree: structuredClone(parent.tree),
    inheritance: { parent: { page_id: parent.page.id, snapshot_id: snapshotID, revision }, edits: { inserts: [], overrides: [] } },
  };
}

function replacePointer(root: JsonObject, path: string, value: JsonValue): JsonObject {
  if (!path.startsWith("/") || /~(?![01])/u.test(path)) throw new Error("Некорректный JSON Pointer");
  const parts = path.slice(1).split("/").map((part) => part.replace(/~1/g, "/").replace(/~0/g, "~"));
  const copy = structuredClone(root);
  let current: JsonObject | JsonValue[] = copy;
  for (let i = 0; i < parts.length; i += 1) {
    const key = parts[i]!;
    if (!Object.hasOwn(current, key) || Array.isArray(current) && !/^(0|[1-9][0-9]*)$/u.test(key)) throw new Error("Путь отсутствует");
    if (i === parts.length - 1) {
      if (Array.isArray(current)) current[Number(key)] = value;
      else current[key] = value;
      return copy;
    }
    const next: JsonValue | undefined = Array.isArray(current) ? current[Number(key)] : current[key];
    if (next === null || typeof next !== "object") throw new Error("Путь отсутствует");
    current = next;
  }
  throw new Error("Путь отсутствует");
}

export function setTreeOverride(config: FeaturePageConfig, id: string, area: "arguments" | "bindings", path: string, value: JsonValue): FeaturePageConfig {
  if (!config.inheritance) throw new Error("Нет родительского шаблона");
  const next = structuredClone(config);
  const placement = next.tree.placements.find((item) => item.id === id);
  const paths = area === "arguments" ? placement?.policy.argument_paths : placement?.policy.binding_paths;
  if (!placement || !paths?.includes(path)) throw new Error("Изменение не разрешено шаблоном");
  placement[area] = replacePointer(placement[area], path, value);
  const edits = next.inheritance!.edits;
  edits.overrides = edits.overrides.filter((edit) => !(edit.placement_id === id && edit.area === area && edit.path === path));
  edits.overrides.push({ placement_id: id, area, path, value });
  return next;
}

export function insertTreePlacement(config: FeaturePageConfig, placement: FeatureTreePlacement, beforeID = ""): FeaturePageConfig {
  const next = structuredClone(config);
  const parent = next.tree.placements.find((item) => item.id === placement.parent_id);
  if (!parent || next.tree.placements.some((item) => item.id === placement.id)) throw new Error("Некорректное размещение");
  const inherited = next.inheritance && !next.inheritance.edits.inserts.some((edit) => edit.placement.id === parent.id);
  if (inherited && !parent.policy.insert_slots.includes(placement.slot)) throw new Error("Слот закрыт шаблоном");
  const before = beforeID ? next.tree.placements.findIndex((item) => item.id === beforeID &&
    item.parent_id === placement.parent_id && item.slot === placement.slot) : -1;
  if (beforeID && before < 0) throw new Error("Соседнее размещение отсутствует");
  next.tree.placements.splice(before < 0 ? next.tree.placements.length : before, 0, placement);
  next.inheritance?.edits.inserts.push({ placement, ...(beforeID ? { before_id: beforeID } : {}) });
  return next;
}

export function updateOwnedPlacement(config: FeaturePageConfig, placement: FeatureTreePlacement): FeaturePageConfig {
  const next = structuredClone(config);
  const index = next.tree.placements.findIndex((item) => item.id === placement.id);
  if (index < 0) throw new Error("Размещение отсутствует");
  const insert = next.inheritance?.edits.inserts.find((item) => item.placement.id === placement.id);
  if (next.inheritance && !insert) throw new Error("Размещение принадлежит шаблону");
  next.tree.placements[index] = placement;
  if (insert) insert.placement = placement;
  return next;
}

export function removeOwnedPlacement(config: FeaturePageConfig, id: string): FeaturePageConfig {
  if (config.tree.placements[0]?.id === id) throw new Error("Нельзя удалить документ");
  const next = structuredClone(config);
  const removed = new Set([id]);
  for (const item of next.tree.placements) if (removed.has(item.parent_id)) removed.add(item.id);
  if (next.inheritance) {
    const local = new Set(next.inheritance.edits.inserts.map((item) => item.placement.id));
    if ([...removed].some((item) => !local.has(item))) throw new Error("Размещение принадлежит шаблону");
    next.inheritance.edits.inserts = next.inheritance.edits.inserts.filter((item) => !removed.has(item.placement.id));
  }
  next.tree.placements = next.tree.placements.filter((item) => !removed.has(item.id));
  return next;
}

export function resetTreeOverride(config: FeaturePageConfig, parent: FeaturePageConfig, id: string, area: "arguments" | "bindings", path: string): FeaturePageConfig {
  if (!config.inheritance) throw new Error("Нет родительского шаблона");
  const next = structuredClone(config);
  const edits = next.inheritance!.edits;
  edits.overrides = edits.overrides.filter((edit) => !(edit.placement_id === id && edit.area === area && edit.path === path));
  next.tree = structuredClone(parent.tree);
  for (const edit of edits.overrides) {
    const placement = next.tree.placements.find((item) => item.id === edit.placement_id);
    if (!placement) throw new Error("Размещение отсутствует");
    placement[edit.area] = replacePointer(placement[edit.area], edit.path, edit.value);
  }
  for (const insert of edits.inserts) {
    const before = insert.before_id ? next.tree.placements.findIndex((item) => item.id === insert.before_id) : -1;
    next.tree.placements.splice(before < 0 ? next.tree.placements.length : before, 0, structuredClone(insert.placement));
  }
  return next;
}

export function moveTreePlacement(config: FeaturePageConfig, id: string, direction: -1 | 1): FeaturePageConfig {
  if (config.inheritance) throw new Error("Порядок наследуется от шаблона");
  const next = structuredClone(config);
  const placement = next.tree.placements.find((item) => item.id === id);
  if (!placement?.parent_id) return next;
  const siblings = next.tree.placements.filter((item) => item.parent_id === placement.parent_id && item.slot === placement.slot);
  const from = siblings.findIndex((item) => item.id === id);
  const other = siblings[from + direction];
  if (!other) return next;
  const first = next.tree.placements.findIndex((item) => item.id === id);
  const second = next.tree.placements.findIndex((item) => item.id === other.id);
  [next.tree.placements[first], next.tree.placements[second]] = [next.tree.placements[second]!, next.tree.placements[first]!];
  // Restore parent-before-child order while retaining each sibling's subtree.
  const nodes = next.tree.placements;
  const ordered: FeatureTreePlacement[] = [];
  const visit = (node: FeatureTreePlacement) => {
    ordered.push(node);
    for (const child of nodes.filter((item) => item.parent_id === node.id)) visit(child);
  };
  if (nodes[0]) visit(nodes[0]);
  next.tree.placements = ordered;
  return next;
}

export function rebaseFeaturePage(child: FeaturePageConfig, parent: FeaturePageConfig, snapshotID: string, revision: number, builds: FeatureBuild[]): FeaturePageConfig {
  if (!child.inheritance || child.inheritance.parent.page_id !== parent.page.id) throw new Error("Родитель не совпадает");
  const next = structuredClone(child);
  const inheritance = next.inheritance!;
  inheritance.parent = { page_id: parent.page.id, snapshot_id: snapshotID, revision };
  next.tree = structuredClone(parent.tree);
  const inherited = new Set(next.tree.placements.map((item) => item.id));
  const overridden = new Set<string>();
  for (const edit of inheritance.edits.overrides) {
    const node = next.tree.placements.find((item) => item.id === edit.placement_id);
    const key = JSON.stringify([edit.placement_id, edit.area, edit.path]);
    const allowed = edit.area === "arguments" ? node?.policy.argument_paths : node?.policy.binding_paths;
    if (!node || overridden.has(key) || !allowed?.includes(edit.path)) throw new Error("Переопределение больше не разрешено: " + edit.path);
    overridden.add(key);
    node[edit.area] = replacePointer(node[edit.area], edit.path, edit.value);
  }
  for (const insert of inheritance.edits.inserts) {
    const node = insert.placement;
    const owner = next.tree.placements.find((item) => item.id === node.parent_id);
    if (!owner || next.tree.placements.some((item) => item.id === node.id) ||
        inherited.has(owner.id) && !owner.policy.insert_slots.includes(node.slot)) throw new Error("Слот больше не разрешён: " + node.slot);
    const index = insert.before_id ? next.tree.placements.findIndex((item) => item.id === insert.before_id &&
      item.parent_id === node.parent_id && item.slot === node.slot) : next.tree.placements.length;
    if (index < 0) throw new Error("Позиция вставки отсутствует");
    next.tree.placements.splice(index, 0, structuredClone(node));
  }
  const seen = new Map<string, { node: FeatureTreePlacement; depth: number }>();
  const counts = new Map<string, number>();
  for (const [index, node] of next.tree.placements.entries()) {
    const build = builds.find((item) => item.key === node.feature.key && item.version === node.feature.version && item.digest === node.feature.digest);
    const caps = build?.manifest.composition;
    const owner = seen.get(node.parent_id);
    const parentBuild = owner && builds.find((item) => item.key === owner.node.feature.key && item.version === owner.node.feature.version);
    const slot = parentBuild?.manifest.composition.slots.find((item) => item.id === node.slot);
    if (!caps?.ui || !caps.modes.includes(node.mode) || seen.has(node.id) || index === 0 && (!caps.document || node.parent_id || node.slot || node.mode !== "prerender") ||
      index > 0 && (!owner || !slot?.accepts.includes(node.feature.key) || caps.document || owner.node.mode === "client" && node.mode === "prerender")) {
      throw new Error("Некорректное размещение: " + node.id);
    }
    const depth = (owner?.depth ?? 0) + 1;
    if (depth > 32 || next.tree.placements.length > 2048) throw new Error("Превышен размер дерева");
    const slotKey = JSON.stringify([node.parent_id, node.slot]);
    counts.set(slotKey, (counts.get(slotKey) ?? 0) + 1);
    seen.set(node.id, { node, depth });
  }
  for (const { node } of seen.values()) {
    const caps = builds.find((item) => item.key === node.feature.key && item.version === node.feature.version)!.manifest.composition;
    for (const slot of caps.slots) {
      const count = counts.get(JSON.stringify([node.id, slot.id])) ?? 0;
      if (count < slot.min || count > slot.max) throw new Error("Нарушена вместимость слота: " + slot.id);
    }
  }
  return next;
}

export function treeDiff(before: FeaturePageConfig, after: FeaturePageConfig): string[] {
  const old = new Map(before.tree.placements.map((node) => [node.id, node]));
  const next = new Map(after.tree.placements.map((node) => [node.id, node]));
  const result: string[] = [];
  for (const [id, node] of next) {
    const previous = old.get(id);
    if (!previous) result.push("+ " + node.feature.key + " · " + id);
    else if (JSON.stringify(previous) !== JSON.stringify(node)) result.push("~ " + node.feature.key + " · " + id);
  }
  for (const [id, node] of old) if (!next.has(id)) result.push("− " + node.feature.key + " · " + id);
  if (!result.length && JSON.stringify(before.tree) !== JSON.stringify(after.tree)) result.push("Изменён порядок размещений");
  return result;
}
