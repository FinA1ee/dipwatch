type Props = {
  webhook: string;
  bark: string;
  email: boolean;
  emailAvailable: boolean;
  address: string;
  saving: boolean;
  testing: boolean;
  canTest: boolean;
  message: { ok: boolean; text: string } | null;
  onWebhook: (v: string) => void;
  onBark: (v: string) => void;
  onEmail: (v: boolean) => void;
  onSave: () => void;
  onTest: () => void;
};

const button = "rounded-[14px] bg-white px-3 py-1.5 font-medium hover:bg-paper disabled:opacity-50";

export function SettingsForm(p: Props) {
  return (
    <form
      className="space-y-3 text-sm"
      onSubmit={(e) => {
        e.preventDefault();
        p.onSave();
      }}
    >
      <label className="block space-y-1">
        <span className="font-medium">Feishu or Lark bot webhook</span>
        <input
          value={p.webhook}
          onChange={(e) => p.onWebhook(e.target.value)}
          placeholder="https://open.feishu.cn/open-apis/bot/v2/hook/…"
          className="block w-full rounded border border-rule px-2 py-1 font-mono"
        />
        <span className="block text-muted">
          In a Feishu group: Settings → Bots → Add bot → Custom bot, then copy its webhook address. Leave
          empty to turn Feishu alerts off.
        </span>
      </label>
      <label className="block space-y-1">
        <span className="font-medium">iPhone push (Bark)</span>
        <input
          value={p.bark}
          onChange={(e) => p.onBark(e.target.value)}
          placeholder="https://api.day.app/yourkey/"
          className="block w-full rounded border border-rule px-2 py-1 font-mono"
        />
        <span className="block text-muted">
          Install the free Bark app from the App Store, open it and copy the address it shows. Tapping an
          alert opens the listing. Leave empty to turn Bark alerts off.
        </span>
      </label>
      <label className="flex items-center gap-2">
        <input
          type="checkbox"
          checked={p.email && p.emailAvailable}
          disabled={!p.emailAvailable}
          onChange={(e) => p.onEmail(e.target.checked)}
        />
        Email alerts to {p.address}
        {!p.emailAvailable && <span className="text-muted">(not available yet on this site)</span>}
      </label>
      <div className="flex flex-wrap items-center gap-3">
        <button type="submit" disabled={p.saving} className={button}>
          Save
        </button>
        <button type="button" onClick={p.onTest} disabled={!p.canTest || p.testing} className={button}>
          Send a test message
        </button>
        {p.message && <span className={p.message.ok ? "text-drop" : "text-rose-700"}>{p.message.text}</span>}
      </div>
    </form>
  );
}
