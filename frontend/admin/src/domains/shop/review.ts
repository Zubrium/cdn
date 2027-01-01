import type { FeaturePageConfig } from "@/types";

export function reviewChanges(before: FeaturePageConfig, after: FeaturePageConfig): string[] {
  const changes: string[] = [];
  const previous = new Map(before.tree.placements.map((p) => [p.id, p]));
  const show = (value: unknown) => {
    const text = JSON.stringify(value) ?? "∅";
    return text.length > 240 ? text.slice(0, 240) + "…" : text;
  };
  for (const p of after.tree.placements) {
    const old = previous.get(p.id);
    previous.delete(p.id);
    if (!old) { changes.push("+ " + p.feature.key + " · " + p.id); continue; }
    const label = p.feature.key + " · " + p.id;
    for (const field of ["feature", "parent_id", "slot", "mode", "arguments", "bindings", "policy"] as const) {
      if (JSON.stringify(old[field]) !== JSON.stringify(p[field])) {
        changes.push(label + " · " + field + " · " + show(old[field]) + " → " + show(p[field]));
      }
    }
  }
  for (const p of previous.values()) changes.push("− " + p.feature.key + " · " + p.id);
  const oldOrder = before.tree.placements.map((p) => p.id);
  const newOrder = after.tree.placements.map((p) => p.id);
  if (JSON.stringify(oldOrder) !== JSON.stringify(newOrder)) changes.push("Изменён порядок размещений");
  const oldPins = new Map((before.dependency_lock ?? []).map((p) => [p.key, p]));
  for (const pin of after.dependency_lock ?? []) {
    const old = oldPins.get(pin.key);
    oldPins.delete(pin.key);
    if (JSON.stringify(old) !== JSON.stringify(pin)) changes.push("Библиотека " + pin.key + " · " + show(old) + " → " + show(pin));
  }
  for (const pin of oldPins.values()) changes.push("Удалена библиотека " + pin.key + " · " + show(pin));
  return changes;
}
