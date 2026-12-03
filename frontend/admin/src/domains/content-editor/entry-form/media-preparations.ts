import type { MediaRenditionContext } from "@/types";

export function currentMediaPreparations(
  target: { preparationFieldId?: string; preparations?: MediaRenditionContext[] } | null,
  preparationsByFieldId?: Record<string, MediaRenditionContext[]>,
): MediaRenditionContext[] {
  if (!target) return [];
  if (target.preparationFieldId !== undefined) {
    return preparationsByFieldId?.[target.preparationFieldId] ?? [];
  }
  return target.preparations ?? [];
}
