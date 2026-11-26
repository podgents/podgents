import { act, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

/**
 * Sentinel behavior: it reads the next page when the end of the list becomes visible,
 * never twice for the same observer callback burst, and disappears once the list is done.
 */

type Entry = Pick<IntersectionObserverEntry, "isIntersecting"> & { target: Element };

class ObserverStub {
  static instances: ObserverStub[] = [];
  readonly callback: IntersectionObserverCallback;
  readonly options: IntersectionObserverInit | undefined;
  readonly targets = new Set<Element>();

  constructor(callback: IntersectionObserverCallback, options?: IntersectionObserverInit) {
    this.callback = callback;
    this.options = options;
    ObserverStub.instances.push(this);
  }

  observe(target: Element) {
    this.targets.add(target);
  }

  unobserve(target: Element) {
    this.targets.delete(target);
  }

  disconnect() {
    this.targets.clear();
  }

  takeRecords(): IntersectionObserverEntry[] {
    return [];
  }

  enter() {
    const entries = [...this.targets].map((target) => ({ target, isIntersecting: true }) as Entry);
    this.callback(entries as IntersectionObserverEntry[], this as unknown as IntersectionObserver);
  }
}

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  ObserverStub.instances = [];
  vi.stubGlobal("IntersectionObserver", ObserverStub);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("自动加载更多", () => {
  it("进入视口时请求下一页，同一批回调只请求一次", () => {
    const loadMore = vi.fn();
    render(wrap(<AutoLoadMore hasMore loading={false} onLoadMore={loadMore} />));

    const observer = ObserverStub.instances[0]!;
    expect(observer).toBeDefined();
    act(() => {
      observer.enter();
      observer.enter();
    });
    expect(loadMore).toHaveBeenCalledTimes(1);
  });

  it("加载完成后仍可继续请求下一页", () => {
    const loadMore = vi.fn();
    const { rerender } = render(wrap(<AutoLoadMore hasMore loading={false} onLoadMore={loadMore} />));
    const observer = ObserverStub.instances[0]!;

    act(() => observer.enter());
    expect(loadMore).toHaveBeenCalledTimes(1);

    rerender(wrap(<AutoLoadMore hasMore loading onLoadMore={loadMore} />));
    rerender(wrap(<AutoLoadMore hasMore loading={false} onLoadMore={loadMore} />));
    act(() => observer.enter());
    expect(loadMore).toHaveBeenCalledTimes(2);
  });

  it("列表读完时移除标记并停止观察", () => {
    const loadMore = vi.fn();
    const { container, rerender } = render(wrap(<AutoLoadMore hasMore loading={false} onLoadMore={loadMore} />));
    expect(container.querySelector('[data-slot="auto-load-more"]')).not.toBeNull();
    const observer = ObserverStub.instances[0]!;

    rerender(wrap(<AutoLoadMore hasMore={false} loading={false} onLoadMore={loadMore} />));
    expect(container.querySelector('[data-slot="auto-load-more"]')).toBeNull();
    expect(observer.targets.size).toBe(0);
  });
});
