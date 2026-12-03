from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class ReverseProxySsoOutboundDocsTest(unittest.TestCase):
    def test_reverse_proxy_mirror_matches_source(self):
        self.assertEqual(
            (ROOT / "docs/REVERSE_PROXY.md").read_bytes(),
            (ROOT / "frontend-modern/public/docs/REVERSE_PROXY.md").read_bytes(),
        )

    def test_reverse_proxy_documents_sso_outbound_boundaries_and_links_oidc(self):
        proxy = norm(
            (ROOT / "docs/REVERSE_PROXY.md")
            .read_text(encoding="utf-8")
            .split("### Other Issues\n", 1)[1]
        )
        for phrase in (
            "**SSO discovery, token, JWKS, or SAML metadata fetches blocked behind a proxy**",
            "loopback (`127.0.0.0/8`, `::1`)",
            "link-local (`169.254.0.0/16`, `fe80::/10`, including rootless Podman host gateways such as `169.254.1.1`)",
            "`redirects must stay on the same origin`",
            "[Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches)",
        ):
            with self.subTest(doc="REVERSE_PROXY.md", phrase=phrase):
                self.assertIn(phrase, proxy)

        oidc = (ROOT / "docs/OIDC.md").read_text(encoding="utf-8")
        self.assertIn("### Outbound network boundaries for IdP fetches", oidc)

        outbound = (ROOT / "pkg/securityutil/outbound_http.go").read_text(
            encoding="utf-8"
        )
        for marker in (
            "loopback addresses are not allowed",
            "link-local addresses are not allowed",
            "redirects must stay on the same origin",
        ):
            with self.subTest(source="outbound_http.go", marker=marker):
                self.assertIn(marker, outbound)


if __name__ == "__main__":
    unittest.main()
