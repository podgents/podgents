import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { toast as sonnerToast } from "sonner";

import {
  CertificateDialog,
  CertificateRowCard,
  DnsCredentialsDialog,
  hasInFlightCertificate,
} from "@/components/infra/CertificateDialogs";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import type { Certificate, DNSCredential } from "@/lib/infra";
import { PreferencesProvider } from "@/providers/preferences";

const mockApi = vi.hoisted(() => ({
  issueCertificate: vi.fn(),
  importCertificate: vi.fn(),
  renewCertificate: vi.fn(),
  syncCertificate: vi.fn(),
  createDNSCredential: vi.fn(),
  deleteDNSCredential: vi.fn(),
  listDNSCredentials: vi.fn(),
  listDNSProviders: vi.fn(),
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "ws-1", token: "tok" },
      user: { id: "u-1", display_name: "Owner" },
      role: "owner",
      can: () => true,
    }),
  };
});

vi.mock("@/lib/infra", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/infra")>();
  return {
    ...actual,
    issueCertificate: (...args: unknown[]) => mockApi.issueCertificate(...args),
    importCertificate: (...args: unknown[]) => mockApi.importCertificate(...args),
    renewCertificate: (...args: unknown[]) => mockApi.renewCertificate(...args),
    syncCertificate: (...args: unknown[]) => mockApi.syncCertificate(...args),
    createDNSCredential: (...args: unknown[]) => mockApi.createDNSCredential(...args),
    deleteDNSCredential: (...args: unknown[]) => mockApi.deleteDNSCredential(...args),
    listDNSCredentials: (...args: unknown[]) => mockApi.listDNSCredentials(...args),
    listDNSProviders: (...args: unknown[]) => mockApi.listDNSProviders(...args),
  };
});

function wrap(ui: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider preferred="zh-CN">
        <ToastProvider>{ui}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("ACME certificates and DNS credentials UI", () => {
  afterEach(() => {
    sonnerToast.dismiss();
    cleanup();
    vi.clearAllMocks();
  });
  it("renders ACME metadata, triggers one-click renew and gateway sync", async () => {
    mockApi.renewCertificate.mockResolvedValue({ id: "cert-1", renewal_status: "renewing" });
    mockApi.syncCertificate.mockResolvedValue({ id: "cert-1", last_sync_status: "synced" });

    const onChanged = vi.fn();
    const onDelete = vi.fn();
    const cert: Certificate = {
      id: "cert-1",
      name: "chenpeman.cloud wildcard",
      source: "acme",
      challenge_type: "dns01",
      dns_provider: "cloudflare",
      auto_renew: true,
      renew_before_days: 30,
      renewal_status: "succeeded",
      last_renewed_at: "2026-12-10T00:00:00Z",
      last_sync_status: "partial",
      last_sync_error: "hk-cluster: timeout",
      domains: ["*.chenpeman.cloud", "chenpeman.cloud"],
      not_before: "2026-12-10T00:00:00Z",
      not_after: "2027-03-10T00:00:00Z",
      state: "valid",
      private_key_configured: true,
      bound_route_count: 2,
    };

    render(
      wrap(
        <CertificateRowCard
          certificate={cert}
          canManage
          onChanged={onChanged}
          onDelete={onDelete}
        />,
      ),
    );

    expect(screen.getByText("chenpeman.cloud wildcard")).toBeInTheDocument();
    expect(screen.getByText("ACME")).toBeInTheDocument();
    expect(screen.getByText("Cloudflare")).toBeInTheDocument();
    expect(screen.getByText("自动续签")).toBeInTheDocument();
    expect(screen.getByText("部分同步")).toBeInTheDocument();
    expect(screen.getByText("hk-cluster: timeout")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "立即续签" }));
    await waitFor(() => {
      expect(mockApi.renewCertificate).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "ws-1" }),
        "ws-1",
        "cert-1",
      );
    });

    fireEvent.click(screen.getByRole("button", { name: "同步网关" }));
    await waitFor(() => {
      expect(mockApi.syncCertificate).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "ws-1" }),
        "ws-1",
        "cert-1",
      );
    });
    expect(await screen.findByText("已同步到集群网关")).toBeInTheDocument();
  });

  it("shows error toast instead of synced when sync returns failed status", async () => {
    mockApi.syncCertificate.mockResolvedValue({
      id: "cert-2",
      last_sync_status: "failed",
      last_sync_error: "hk-cluster: connection refused",
    });

    const cert: Certificate = {
      id: "cert-2",
      name: "failed-sync-cert",
      source: "acme",
      last_sync_status: "pending",
      domains: ["app.example.com"],
      not_after: "2027-03-10T00:00:00Z",
      state: "valid",
      private_key_configured: true,
      bound_route_count: 1,
    };

    render(
      wrap(
        <CertificateRowCard
          certificate={cert}
          canManage
          onChanged={vi.fn()}
          onDelete={vi.fn()}
        />,
      ),
    );

    expect(screen.getByText("待同步")).toBeInTheDocument();
    expect(hasInFlightCertificate([cert])).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "同步网关" }));
    expect(await screen.findByText("hk-cluster: connection refused")).toBeInTheDocument();
    expect(screen.queryByText("已同步到集群网关")).not.toBeInTheDocument();
  });

  it("shows pending toast instead of empty-routes notice when sync remains pending", async () => {
    mockApi.syncCertificate.mockResolvedValue({
      id: "cert-3",
      last_sync_status: "pending",
    });

    const cert: Certificate = {
      id: "cert-3",
      name: "pending-sync-cert",
      source: "acme",
      last_sync_status: "pending",
      domains: ["pending.example.com"],
      not_after: "2027-03-10T00:00:00Z",
      state: "valid",
      private_key_configured: true,
      bound_route_count: 1,
    };

    render(
      wrap(
        <CertificateRowCard
          certificate={cert}
          canManage
          onChanged={vi.fn()}
          onDelete={vi.fn()}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "同步网关" }));
    await waitFor(() => {
      expect(mockApi.syncCertificate).toHaveBeenCalled();
    });
    expect(screen.queryByText("暂无已下发的绑定入口")).not.toBeInTheDocument();
  });

  it("submits ACME issuance from CertificateDialog", async () => {
    const creds: DNSCredential[] = [
      { id: "cred-cf", name: "Cloudflare Prod", provider: "cloudflare", configured: true, bound_certificate_count: 0 },
    ];
    mockApi.listDNSCredentials.mockResolvedValue(creds);
    mockApi.listDNSProviders.mockResolvedValue([]);
    mockApi.issueCertificate.mockResolvedValue({ id: "cert-new", name: "wildcard", state: "pending" });

    const onClose = vi.fn();
    const onDone = vi.fn();
    render(wrap(<CertificateDialog open onClose={onClose} onDone={onDone} />));

    fireEvent.change(screen.getByLabelText("证书名称"), { target: { value: "wildcard" } });
    fireEvent.change(screen.getByLabelText("域名"), { target: { value: "*.example.com, example.com" } });

    await waitFor(() => {
      expect(screen.getByRole("button", { name: "自动签发" })).not.toBeDisabled();
    });
    fireEvent.click(screen.getByRole("button", { name: "自动签发" }));

    await waitFor(() => {
      expect(mockApi.issueCertificate).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "ws-1" }),
        "ws-1",
        expect.objectContaining({
          name: "wildcard",
          domains: ["*.example.com", "example.com"],
          dns_credential_id: "cred-cf",
          auto_renew: true,
        }),
      );
    });
  });

  it("creates a DNS credential in DnsCredentialsDialog", async () => {
    mockApi.listDNSCredentials.mockResolvedValue([]);
    mockApi.listDNSProviders.mockResolvedValue([
      {
        id: "cloudflare",
        name: "Cloudflare",
        fields: [{ key: "api_token", label: "API Token", secret: true, required: true }],
      },
    ]);
    mockApi.createDNSCredential.mockResolvedValue({
      id: "cred-1",
      name: "CF Main",
      provider: "cloudflare",
      configured: true,
      bound_certificate_count: 0,
    });

    const onCreated = vi.fn();
    render(wrap(<DnsCredentialsDialog open onClose={vi.fn()} onCreated={onCreated} />));

    fireEvent.click(screen.getByRole("button", { name: "新增凭据" }));
    fireEvent.change(screen.getByLabelText("凭据名称"), { target: { value: "CF Main" } });
    fireEvent.change(screen.getByLabelText("API Token"), { target: { value: "cf-tok-secret" } });
    fireEvent.click(screen.getByRole("button", { name: "新增凭据" }));

    await waitFor(() => {
      expect(mockApi.createDNSCredential).toHaveBeenCalledWith(
        expect.objectContaining({ workspaceId: "ws-1" }),
        "ws-1",
        {
          name: "CF Main",
          provider: "cloudflare",
          credentials: { api_token: "cf-tok-secret" },
        },
      );
      expect(onCreated).toHaveBeenCalled();
    });
  });
});
