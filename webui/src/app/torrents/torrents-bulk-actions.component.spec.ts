import {
  ComponentFixture,
  fakeAsync,
  TestBed,
  tick,
} from "@angular/core/testing";
import {
  HttpBackend,
  HttpRequest,
  HttpResponse,
  HttpEvent,
} from "@angular/common/http";
import { provideNoopAnimations } from "@angular/platform-browser/animations";
import { Observable, of, Subject } from "rxjs";
import { appConfig } from "../app.config";
import * as generated from "../graphql/generated";
import { TAG_SUGGESTION_DEBOUNCE_MS } from "./tag-suggestions";
import { TorrentsBulkActionsComponent } from "./torrents-bulk-actions.component";

/**
 * 假的 HTTP 后端：记录 GraphQL 请求变量并返回固定建议响应，
 * 避免依赖真实网络（fake async 测试内禁止 XHR）。
 */
class FakeHttpBackend implements HttpBackend {
  calls: Array<{ prefix: string; exclusions: string[] }> = [];

  handle(req: HttpRequest<unknown>): Observable<HttpEvent<unknown>> {
    const body = req.body as {
      variables?: { input?: { prefix: string; exclusions: string[] } };
    };
    this.calls.push(body.variables?.input ?? { prefix: "", exclusions: [] });
    const response = {
      data: {
        torrent: {
          __typename: "TorrentQuery",
          suggestTags: {
            __typename: "TorrentSuggestTagsResult",
            suggestions: [
              { __typename: "SuggestedTag", name: "alpha", count: 1 },
            ],
          },
        },
      },
    };
    return of(new HttpResponse({ body: response }));
  }
}

describe("TorrentsBulkActionsComponent", () => {
  let fixture: ComponentFixture<TorrentsBulkActionsComponent>;
  let component: TorrentsBulkActionsComponent;
  let backend: FakeHttpBackend;
  let selectedItemsSubject: Subject<generated.TorrentContent[]>;

  beforeEach(async () => {
    backend = new FakeHttpBackend();
    selectedItemsSubject = new Subject<generated.TorrentContent[]>();
    await TestBed.configureTestingModule({
      ...appConfig,
      providers: [
        ...appConfig.providers,
        provideNoopAnimations(),
        { provide: HttpBackend, useValue: backend },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(TorrentsBulkActionsComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput("selectedItems$", selectedItemsSubject);
  });

  it("should create", () => {
    fixture.detectChanges();
    expect(component).toBeTruthy();
  });

  it("refreshes suggestions after the input debounce window", fakeAsync(() => {
    fixture.detectChanges();
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(backend.calls).toEqual([{ prefix: "", exclusions: [] }]);
    component.newTagCtrl.setValue("ab");
    tick(TAG_SUGGESTION_DEBOUNCE_MS - 1);
    expect(backend.calls.length).toBe(1);
    tick(1);
    expect(backend.calls).toEqual([
      { prefix: "", exclusions: [] },
      { prefix: "ab", exclusions: [] },
    ]);
  }));

  it("refreshes immediately when exclusions change via addTag", fakeAsync(() => {
    fixture.detectChanges();
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    backend.calls.length = 0;
    component.addTag("new");
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(backend.calls).toEqual([{ prefix: "", exclusions: ["new"] }]);
  }));

  it("cancels selectedItems and suggestion subscriptions on destroy", fakeAsync(() => {
    fixture.detectChanges();
    fixture.destroy();
    backend.calls.length = 0;
    component.newTagCtrl.setValue("after-destroy");
    tick(TAG_SUGGESTION_DEBOUNCE_MS + 10);
    expect(backend.calls).toEqual([]);
    const before = component.selectedItems;
    selectedItemsSubject.next([
      { infoHash: "h" } as unknown as generated.TorrentContent,
    ]);
    expect(component.selectedItems).toBe(before);
  }));
});
