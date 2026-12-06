import { useRef, useState, type FormEvent } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { api } from "@/api";
import { useAuth } from "@/app/auth";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { errorMessage } from "@/lib/errors";
import { hasGroupAccess } from "@/lib/permissions";
import { normalizeLocaleConfiguration } from "./locale-config";

export default function ContentLocaleSetup({ onRetry }: { onRetry: () => void }) {
  const { principal } = useAuth();
  const queryClient = useQueryClient();
  const canManage = hasGroupAccess(principal, "content", 2);
  const [localeInput, setLocaleInput] = useState("");
  const [defaultLocaleInput, setDefaultLocaleInput] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const attempt = useRef<{ fingerprint: string; key: string } | null>(null);

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setError("");
    const normalized = normalizeLocaleConfiguration(localeInput, defaultLocaleInput);
    if (!normalized.ok) {
      setError(normalized.error);
      return;
    }

    const input = { expected_revision: 0, locales: normalized.locales, default_locale: normalized.defaultLocale };
    const fingerprint = JSON.stringify(input);
    if (attempt.current?.fingerprint !== fingerprint) {
      attempt.current = { fingerprint, key: crypto.randomUUID() };
    }
    setSaving(true);
    try {
      const saved = await api.contentEngine.replaceLocaleConfig(input, attempt.current.key);
      attempt.current = null;
      queryClient.setQueryData(["content", "locales"], saved);
      await queryClient.invalidateQueries({ queryKey: ["content", "locales"] });
    } catch (reason) {
      setError(errorMessage(reason));
    } finally {
      setSaving(false);
    }
  };

  return <div className="page-grid">
    <section className="mx-auto w-full max-w-2xl rounded-xl border border-border bg-card p-5 sm:p-7" aria-labelledby="content-locale-setup-title">
      <h1 id="content-locale-setup-title" className="text-xl font-semibold">Настройка локалей контента</h1>
      <p className="mt-2 text-sm leading-6 text-muted-foreground">Для редактора нужен общий список языков и одна локаль по умолчанию. Настройка применяется ко всему контенту системы.</p>
      {canManage ? <form className="mt-6 space-y-4" onSubmit={(event) => void save(event)}>
        <label className="block space-y-1.5 text-sm">
          <span className="font-medium">Поддерживаемые локали</span>
          <Input className="min-h-11" autoComplete="off" value={localeInput} onChange={(event) => setLocaleInput(event.currentTarget.value)} placeholder="ru-RU, en-US" aria-describedby="content-locales-help" required />
          <span id="content-locales-help" className="block text-xs text-muted-foreground">Введите BCP 47 коды через запятую или с новой строки. Коды нормализуются; повторы после нормализации отклоняются.</span>
        </label>
        <label className="block space-y-1.5 text-sm">
          <span className="font-medium">Локаль по умолчанию</span>
          <Input className="min-h-11" autoComplete="off" value={defaultLocaleInput} onChange={(event) => setDefaultLocaleInput(event.currentTarget.value)} placeholder="ru-RU" required />
        </label>
        {error && <div role="alert" className="space-y-2 text-sm text-destructive"><p>{error}</p><Button type="button" variant="outline" className="min-h-11" onClick={onRetry}>Повторить загрузку локалей</Button></div>}
        <div className="flex justify-end border-t border-border pt-4">
          <Button type="submit" className="min-h-11" disabled={saving}>{saving ? "Сохраняем…" : "Сохранить локали"}</Button>
        </div>
      </form> : <p role="status" className="mt-5 rounded-lg border border-warning/40 bg-warning/10 p-3 text-sm">Для первичной настройки требуется уровень записи в группе «Контент».</p>}
    </section>
  </div>;
}
