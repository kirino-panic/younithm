import { endpoints } from "../api";
import { Modal, useData } from "../ui";

const REPO = "https://github.com/kirino-panic/younithm";

// Release images carry the tag ("1.2.0"), edge images "edge-<sha>", local builds "dev".
function build(version?: string): { label: string; value: string; href?: string } | null {
  if (!version) return null;
  if (version.startsWith("edge-")) {
    const sha = version.slice(5);
    return { label: "Commit", value: sha, href: `${REPO}/commit/${sha}` };
  }
  if (version === "dev") return { label: "Build", value: "Development" };
  return { label: "Release", value: version, href: `${REPO}/releases/tag/v${version}` };
}

const link = (href: string, text: string) => <a href={href} target="_blank" rel="noreferrer">{text}</a>;

function AboutCard() {
  const site = useData(() => endpoints.site(), []);
  const b = build(site.data?.version);
  return (
    <div className="about">
      <h3>Younithm ver. ORIGIN</h3>
      {b && <p>{b.label} {b.href ? link(b.href, b.value) : b.value}</p>}
      <p>by kirino • {link(REPO, "github.com/kirino-panic/younithm")}</p>
    </div>
  );
}

// Visitors: a pop-up from the rail.
export function AboutDialog({ onClose }: { onClose: () => void }) {
  return <Modal onClose={onClose}><AboutCard /></Modal>;
}

// Admins: its own tab in the admin window, the same card.
export function AboutPage() {
  return <div className="about-page"><div className="modal"><AboutCard /></div></div>;
}
