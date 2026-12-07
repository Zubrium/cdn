import { errorMessage } from "@/lib/errors";

export type PageTemplateApplicationOutcome<TResult> =
  | { pageID: string; state: "succeeded"; result: TResult }
  | { pageID: string; state: "failed"; error: string };

export async function runPageTemplateApplications<TTarget extends { pageID: string }, TResult>(
  targets: readonly TTarget[],
  apply: (target: TTarget) => Promise<TResult>,
  onOutcome?: (outcome: PageTemplateApplicationOutcome<TResult>) => void,
): Promise<PageTemplateApplicationOutcome<TResult>[]> {
  const outcomes: PageTemplateApplicationOutcome<TResult>[] = [];
  for (const target of targets) {
    let outcome: PageTemplateApplicationOutcome<TResult>;
    try {
      outcome = { pageID: target.pageID, state: "succeeded", result: await apply(target) };
    } catch (error) {
      outcome = { pageID: target.pageID, state: "failed", error: errorMessage(error) };
    }
    outcomes.push(outcome);
    onOutcome?.(outcome);
  }
  return outcomes;
}
