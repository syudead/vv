import { ArrowLeft } from "lucide-react";
import type { ComponentType } from "react";
import { Link, Navigate, useLocation } from "react-router";

import { t } from "../i18n";
import { useDocumentTitle } from "../videoList/pageHooks";
import { useScrollTopOnChange } from "../videoList/useScrollTopOnChange";
import { PageHeader } from "../ui/patterns/page-header";
import {
  SettingsNav,
  SettingsNavItem,
  SettingsPage as SettingsPageLayout,
} from "../ui/patterns/settings-page";
import { Button } from "../ui/shadcn/button";
import AccountSection from "./AccountSection";
import APITokensSection from "./APITokensSection";
import { AutoImportStateSection, AutoImportSwitchSection } from "./AutoImportSection";
import BackgroundWorkSection from "./BackgroundWorkSection";
import SetupSection from "./SetupSection";
import MediaFoldersSection from "./MediaFoldersSection";
import NetworkSection from "./NetworkSection";
import PairingSection from "./PairingSection";
import PasskeysSection from "./PasskeysSection";
import ScanStatusSection from "./ScanStatusSection";
import {
  settingsPagePath,
  settingsPages,
  settingsRoute,
  type SettingsPageEntry,
  type SettingsSectionId,
} from "./settingsPages";
import TranscodingSection from "./TranscodingSection";
import VersionJudgingSection from "./VersionJudgingSection";
import WebhooksSection from "./WebhooksSection";

const sectionComponents: Record<SettingsSectionId, ComponentType> = {
  "background-work": BackgroundWorkSection,
  "scan-status": ScanStatusSection,
  "auto-import-state": AutoImportStateSection,
  "media-folders": MediaFoldersSection,
  "auto-import-switch": AutoImportSwitchSection,
  "version-judging": VersionJudgingSection,
  setup: SetupSection,
  transcoding: TranscodingSection,
  network: NetworkSection,
  pairing: PairingSection,
  account: AccountSection,
  passkeys: PasskeysSection,
  "api-tokens": APITokensSection,
  webhooks: WebhooksSection,
};

function PageList({ current }: { current: SettingsPageEntry }) {
  return (
    <SettingsNav label={t.settings.title}>
      {settingsPages.map((page) => (
        <SettingsNavItem key={page.slug} current={page.slug === current.slug}>
          <Link to={settingsPagePath(page.slug)}>{t.settings.pages[page.slug]}</Link>
        </SettingsNavItem>
      ))}
    </SettingsNav>
  );
}

function PageSections({ page }: { page: SettingsPageEntry }) {
  return page.sections.map((section) => {
    const Section = sectionComponents[section];
    return <Section key={section} />;
  });
}

function SettingsPageView({
  page,
  view,
}: {
  page: SettingsPageEntry;
  view: "list" | "page";
}) {
  const title = t.settings.pages[page.slug];
  useDocumentTitle(title);
  return (
    <SettingsPageLayout
      view={view}
      nav={<PageList current={page} />}
      header={
        <PageHeader
          title={title}
          leading={
            <Button asChild variant="ghost" size="sm">
              <Link to="/settings">
                <ArrowLeft aria-hidden="true" />
                {t.settings.title}
              </Link>
            </Button>
          }
        />
      }
    >
      <PageSections page={page} />
    </SettingsPageLayout>
  );
}

/**
 * Mount only the current page, keyed by route, so navigation discards unsaved drafts and isolates
 * requests. Reset scroll on navigation; CSS chooses the index versus default page at sm.
 */
export default function SettingsPage() {
  const location = useLocation();
  const route = settingsRoute(location.pathname, location.hash);
  useScrollTopOnChange(route.kind === "replace" ? undefined : route.page.slug);
  if (route.kind === "replace") return <Navigate to={route.to} replace />;
  return (
    <SettingsPageView
      key={route.page.slug}
      page={route.page}
      view={route.kind === "list" ? "list" : "page"}
    />
  );
}
