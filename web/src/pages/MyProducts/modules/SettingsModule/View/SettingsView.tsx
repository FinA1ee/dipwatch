import { useEffect, useState } from "react";
import { useAlertSettings } from "@/hooks/useAlertSettings";
import { SettingsForm } from "../Component/SettingsForm";

/** Where alerts go (T6). A form with local state; the Model saves. */
export function SettingsView() {
  const s = useAlertSettings();
  const [webhook, setWebhook] = useState("");
  const [bark, setBark] = useState("");
  const [email, setEmail] = useState(false);
  const [message, setMessage] = useState<{ ok: boolean; text: string } | null>(null);

  useEffect(() => {
    if (s.settings) {
      setWebhook(s.settings.feishu_webhook);
      setBark(s.settings.bark_key);
      setEmail(s.settings.email_alerts);
    }
  }, [s.settings]);

  if (s.loading) return <p className="text-muted">Loading…</p>;
  if (s.error || !s.settings)
    return <p className="text-rose-700">{s.error?.message ?? "Could not load settings"}</p>;

  const saved = s.settings;
  // A test goes to the saved channels, so it waits until edits are saved.
  const unsaved = webhook.trim() !== saved.feishu_webhook || bark.trim() !== saved.bark_key;
  return (
    <SettingsForm
      webhook={webhook}
      bark={bark}
      email={email}
      emailAvailable={s.settings.email_available}
      address={s.settings.email}
      saving={s.save.isPending}
      testing={s.test.isPending}
      canTest={(saved.feishu_webhook !== "" || saved.bark_key !== "") && !unsaved}
      message={message}
      onWebhook={setWebhook}
      onBark={setBark}
      onEmail={setEmail}
      onSave={() =>
        s.save.mutate(
          { feishu: webhook.trim(), bark: bark.trim(), email },
          {
            onSuccess: () => setMessage({ ok: true, text: "Saved." }),
            onError: (e) => setMessage({ ok: false, text: e.message }),
          },
        )
      }
      onTest={() =>
        s.test.mutate(undefined, {
          onSuccess: () => setMessage({ ok: true, text: "Sent. Check your Feishu group or iPhone." }),
          onError: (e) => setMessage({ ok: false, text: e.message }),
        })
      }
    />
  );
}
