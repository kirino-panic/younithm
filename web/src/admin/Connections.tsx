import { useRef, useState } from "react";
import { endpoints, withStepUp, ApiError, type SecretMeta } from "../api";
import { ActionRow, Group, SettingRow, Status, Switch, useData, usePasswordPrompt, useToast } from "../ui";
import { useSession } from "../session";
import { CopyField, listenBrainzUrl, tokenOk } from "../onboarding/scrobble";
import { AdminHead } from "./AdminLayout";

export const PROVIDERS = [
  { key: "musicbrainz", name: "MusicBrainz", fields: [["musicbrainz.contact", "Contact"]] },
  { key: "spotify", name: "Spotify", fields: [["spotify.client_id", "Client ID"], ["spotify.client_secret", "Client secret"]] },
  { key: "apple", name: "Apple Music", fields: [["apple.team_id", "Team ID"], ["apple.key_id", "Key ID"], ["apple.private_key", ".p8 key"]] },
] as const;

export const APPLE_WEB_FLAG = "apple.web_token_enabled";
export const APPLE_WEB_NOTE = "Uses Apple's web player without developer credentials. Experimental: depends on Apple's website and may stop working without notice.";

export function providerFields(p: (typeof PROVIDERS)[number], values: Record<string, string>): readonly (readonly [string, string])[] {
  return p.key === "apple" && values[APPLE_WEB_FLAG] === "true" ? [[APPLE_WEB_FLAG, "Experimental web mode"]] : p.fields;
}

export function Connections() {
  return (
    <>
      <AdminHead title="Connections" />
      <div className="groups">
        <Scrobbling />
        <Providers />
      </div>
    </>
  );
}

// The catalogue providers, each with its own Connect.
function Providers() {
  const secrets = useData(() => endpoints.secrets(), []);
  const meta = (name: string) => secrets.data?.secrets.find((s) => s.name === name);
  return (
    <>
      {PROVIDERS.map((p) => (
        <Provider key={p.key} name={p.name} apple={p.key === "apple"} webMeta={p.key === "apple" ? meta(APPLE_WEB_FLAG) : undefined} fields={p.fields.map(([n, l]) => ({ name: n, label: l, meta: meta(n) }))} onSaved={secrets.reload} />
      ))}
    </>
  );
}

function Provider({ name, apple, webMeta, fields, onSaved }: { name: string; apple: boolean; webMeta?: SecretMeta; fields: { name: string; label: string; meta?: SecretMeta }[]; onSaved: () => void }) {
  const ask = usePasswordPrompt();
  const toast = useToast();
  const [values, setValues] = useState<Record<string, string>>({});
  const [webMode, setWebMode] = useState(false);
  const [busy, setBusy] = useState(false);
  const connected = !!webMeta?.set || fields.every((f) => f.meta?.set);
  const changed = webMode || Object.values(values).some(Boolean);

  const enableWeb = async () => {
    const check = await endpoints.checkConnectionWith("apple", { [APPLE_WEB_FLAG]: "true" });
    if (!check.ok) {
      toast({ text: "Apple's experimental connection is unavailable. Try again later or use developer credentials." });
      return false;
    }
    await withStepUp(() => endpoints.setSecret(APPLE_WEB_FLAG, "true"), ask);
    return true;
  };
  const changeMode = async (enabled: boolean) => {
    setBusy(true);
    try {
      if (enabled) { if (!(await enableWeb())) return; }
      else await withStepUp(() => endpoints.deleteSecret(APPLE_WEB_FLAG), ask);
      setWebMode(false);
      onSaved();
    } catch { toast({ text: "Couldn't change Apple Music mode." }); }
    finally { setBusy(false); }
  };

  const save = async () => {
    setBusy(true);
    try {
      if (apple && webMode) {
        if (!(await enableWeb())) return;
      } else {
        for (const [k, v] of Object.entries(values)) if (v) await withStepUp(() => endpoints.setSecret(k, v), ask);
      }
      setValues({});
      toast({ text: `${name} saved` });
      onSaved();
    } catch {
      toast({ text: `Couldn't save ${name}.` });
    } finally { setBusy(false); }
  };
  const remove = async () => {
    setBusy(true);
    try {
      for (const f of fields) if (f.meta?.set) await withStepUp(() => endpoints.deleteSecret(f.name), ask);
      if (webMeta?.set) await withStepUp(() => endpoints.deleteSecret(APPLE_WEB_FLAG), ask);
      setWebMode(false);
      onSaved();
    } catch { toast({ text: `Couldn't remove ${name}.` }); }
    finally { setBusy(false); }
  };

  if (connected) {
    return (
      <Group title={name}>
        <SettingRow label="Status"><Status ok label={webMeta?.set ? "Experimental web mode enabled" : "Connected"} /></SettingRow>
        {apple && <SettingRow label="Experimental web mode"><Switch label="Experimental web mode" checked={!!webMeta?.set} disabled={busy} onChange={changeMode} /></SettingRow>}
        {webMeta?.set && <div className="row-setting row-note"><span className="faint">{APPLE_WEB_NOTE}</span></div>}
        <ActionRow danger disabled={busy} onClick={remove}>Remove</ActionRow>
      </Group>
    );
  }
  return (
    <Group title={name}>
      {apple && <SettingRow label="Experimental web mode"><Switch label="Experimental web mode" checked={webMode} disabled={busy} onChange={setWebMode} /></SettingRow>}
      {apple && webMode && <div className="row-setting row-note"><span className="faint">{APPLE_WEB_NOTE}</span></div>}
      {(!webMode ? fields : []).map((f) => {
        const placeholder = f.meta?.set ? `Set · ends ${f.meta.hint || "…"}` : f.name === "musicbrainz.contact" ? "Email or site URL" : "";
        const set = (v: string) => setValues({ ...values, [f.name]: v });
        return (
          <SettingRow key={f.name} label={f.label}>
            {f.name === "apple.private_key"
              ? <KeyFile label={f.label} hint={placeholder} onRead={set} />
              : <input className="input row-input" aria-label={f.label} disabled={busy} type={f.name === "musicbrainz.contact" ? "text" : "password"} autoComplete="off" placeholder={placeholder} value={values[f.name] || ""} onChange={(e) => set(e.target.value)} />}
          </SettingRow>
        );
      })}
      <ActionRow disabled={busy || !changed} onClick={save}>{busy ? "Connecting…" : "Connect"}</ActionRow>
    </Group>
  );
}

// Apple's private key comes as an AuthKey_XXXX.p8 file; its text is the secret.
export function KeyFile({ label, hint, onRead, onError }: { label: string; hint: string; onRead: (key: string) => void; onError?: () => void }) {
  const input = useRef<HTMLInputElement>(null);
  const toast = useToast();
  const [file, setFile] = useState("");
  const read = async (f?: File) => {
    if (input.current) input.current.value = "";
    if (!f) return;
    const text = (await f.text()).trim();
    if (!text.includes("PRIVATE KEY")) return onError ? onError() : toast({ text: "That isn't a .p8 key file." });
    setFile(f.name);
    onRead(text);
  };
  return (
    <span className="key-file">
      <span className={file ? "truncate" : "faint truncate"}>{file || hint || "No file"}</span>
      <button type="button" className="btn" aria-label={`Choose ${label} file`} onClick={() => input.current?.click()}>{file ? "Change…" : "Choose file…"}</button>
      <input ref={input} type="file" accept=".p8" hidden onChange={(e) => read(e.target.files?.[0])} />
    </span>
  );
}

// How scrobblers connect: the same three details as onboarding's scrobbler step.
// The token is optional; with it on, scrobblers must send it.
function Scrobbling() {
  const { me } = useSession();
  const cfg = useData(() => endpoints.scrobbling(), []);
  const ask = usePasswordPrompt();
  const toast = useToast();
  const [editing, setEditing] = useState(false);
  const [token, setToken] = useState("");
  const [busy, setBusy] = useState(false);
  const on = !!cfg.data?.require_token;

  const save = async (require: boolean, tok: string) => {
    setBusy(true);
    try {
      await withStepUp(() => endpoints.setScrobbling(require, tok), ask);
      setEditing(false);
      setToken("");
      cfg.reload();
      toast({ text: require ? "Token saved" : "Token turned off" });
    } catch (e) {
      toast({ text: e instanceof ApiError && e.message ? e.message : "Couldn't save." });
    } finally {
      setBusy(false);
    }
  };
  // Turning it on asks for a token first unless one is already stored.
  const toggle = (v: boolean) => {
    if (!v) { setEditing(false); setToken(""); if (on) save(false, ""); return; }
    if (cfg.data?.token_set) save(true, "");
    else setEditing(true);
  };
  const showInput = editing;
  const noToken = on && !cfg.data?.token_set; // an older install: required, but none chosen yet

  return (
    <div>
      <Group title="Scrobbling">
        <SettingRow label="ListenBrainz API URL"><CopyField value={listenBrainzUrl()} label="ListenBrainz API URL" /></SettingRow>
        <SettingRow label="Username"><CopyField value={cfg.data?.username || me?.username || ""} label="Username" /></SettingRow>
        <SettingRow label="Token">
          <span style={{ display: "flex", gap: 8, alignItems: "center" }}>
            {on && !showInput && <button className="btn btn-plain" onClick={() => setEditing(true)}>{noToken ? "Set a token…" : "Change…"}</button>}
            <Switch label="Token" checked={on || editing} onChange={toggle} />
          </span>
        </SettingRow>
        {showInput && (
          <div className="row-setting" style={{ gap: 8 }}>
            <input className="input token-input" aria-label="Token" placeholder="Choose a token" autoFocus autoComplete="off" spellCheck={false}
              maxLength={128} value={token} onChange={(e) => setToken(e.target.value)} onKeyDown={(e) => e.key === "Enter" && tokenOk(token) && save(true, token.trim())} />
            <button className="btn" onClick={() => { setEditing(false); setToken(""); }}>Cancel</button>
            <button className="btn btn-primary" disabled={busy || !tokenOk(token)} onClick={() => save(true, token.trim())}>Save</button>
          </div>
        )}
      </Group>
      {!(noToken && !editing) && <p className="faint ob-note">{on || editing
        ? "Scrobblers send this token. It can't be shown again, so keep a copy."
        : "With no token, anything that can reach this address can add plays."}</p>}
    </div>
  );
}

