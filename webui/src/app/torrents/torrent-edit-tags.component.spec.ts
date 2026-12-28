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
import { Observable, of } from "rxjs";
import { appConfig } from "../app.config";
import * as generated from "../graphql/generated";
import { TAG_SUGGESTION_DEBOUNCE_MS } from "./tag-suggestions";
import { TorrentEditTagsComponent } from "./torrent-edit-tags.component";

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

describe("TorrentEditTagsComponent", () => {
  let fixture: ComponentFixture<TorrentEditTagsComponent>;
  let component: TorrentEditTagsComponent;
  let backend: FakeHttpBackend;

  const torrentContent = {
    infoHash: "hash",
    torrent: { tagNames: ["a"], magnetUri: "" },
  } as unknown as generated.TorrentContent;

  beforeEach(async () => {
    backend = new FakeHttpBackend();
    await TestBed.configureTestingModule({
      ...appConfig,
      providers: [
        ...appConfig.providers,
        provideNoopAnimations(),
        { provide: HttpBackend, useValue: backend },
      ],
    }).compileComponents();
    fixture = TestBed.createComponent(TorrentEditTagsComponent);
    component = fixture.componentInstance;
    fixture.componentRef.setInput("torrentContent", torrentContent);
  });

  it("does not fire a suggestion request before the debounce window", fakeAsync(() => {
    fixture.detectChanges();
    backend.calls.length = 0;
    component.newTagCtrl.setValue("a");
    tick(TAG_SUGGESTION_DEBOUNCE_MS - 1);
    expect(backend.calls).toEqual([]);
    tick(1);
    expect(backend.calls).toEqual([{ prefix: "a", exclusions: ["a"] }]);
    fixture.destroy();
  }));

  it("shows popular tags once on init without per-keystroke requests", fakeAsync(() => {
    fixture.detectChanges();
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(backend.calls).toEqual([{ prefix: "", exclusions: ["a"] }]);
    component.newTagCtrl.setValue("b");
    component.newTagCtrl.setValue("bc");
    component.newTagCtrl.setValue("bcd");
    backend.calls.length = 0;
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(backend.calls).toEqual([{ prefix: "bcd", exclusions: ["a"] }]);
    fixture.destroy();
  }));

  it("updates suggested tags from the response", fakeAsync(() => {
    fixture.detectChanges();
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(component.suggestedTags).toEqual(["alpha"]);
    fixture.destroy();
  }));

  it("stops requesting and updating after destroy", fakeAsync(() => {
    fixture.detectChanges();
    fixture.destroy();
    backend.calls.length = 0;
    component.newTagCtrl.setValue("after-destroy");
    tick(TAG_SUGGESTION_DEBOUNCE_MS + 10);
    expect(backend.calls).toEqual([]);
    expect(component.suggestedTags).toEqual([]);
  }));
});
