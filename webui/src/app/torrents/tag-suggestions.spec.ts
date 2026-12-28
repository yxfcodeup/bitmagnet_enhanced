import { Component, inject, DestroyRef, OnInit } from "@angular/core";
import {
  ComponentFixture,
  fakeAsync,
  TestBed,
  tick,
} from "@angular/core/testing";
import { FormControl } from "@angular/forms";
import { Subject } from "rxjs";
import {
  TAG_SUGGESTION_DEBOUNCE_MS,
  tagSuggestionStream,
} from "./tag-suggestions";

@Component({
  standalone: true,
  template: "",
})
class TagSuggestionHostComponent implements OnInit {
  ctrl = new FormControl<string | null>("");
  calls: Array<[string, string[]]> = [];
  results: string[][] = [];
  loadSubjects: Subject<readonly string[]>[] = [];
  exclusions = ["existing"];

  stream$ = tagSuggestionStream(
    this.ctrl,
    inject(DestroyRef),
    (prefix, exclusions) => {
      this.calls.push([prefix, exclusions]);
      const subject = new Subject<readonly string[]>();
      this.loadSubjects.push(subject);
      return subject.asObservable();
    },
    () => this.exclusions,
  );

  ngOnInit() {
    this.stream$.subscribe((tags) => this.results.push([...tags]));
  }
}

describe("tagSuggestionStream", () => {
  let fixture: ComponentFixture<TagSuggestionHostComponent>;
  let host: TagSuggestionHostComponent;

  beforeEach(async () => {
    await TestBed.configureTestingModule({
      imports: [TagSuggestionHostComponent],
    }).compileComponents();
    fixture = TestBed.createComponent(TagSuggestionHostComponent);
    host = fixture.componentInstance;
  });

  it("debounces input and does not fire before the debounce window", fakeAsync(() => {
    fixture.detectChanges();
    host.calls.length = 0;
    host.ctrl.setValue("a");
    tick(TAG_SUGGESTION_DEBOUNCE_MS - 1);
    expect(host.calls).toEqual([]);
    tick(1);
    expect(host.calls).toEqual([["a", ["existing"]]]);
  }));

  it("treats the empty string as a valid prefix on subscribe", fakeAsync(() => {
    fixture.detectChanges();
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(host.calls).toEqual([["", ["existing"]]]);
  }));

  it("uses only the latest prefix for fast typing with one in-flight request", fakeAsync(() => {
    fixture.detectChanges();
    host.calls.length = 0;
    host.ctrl.setValue("a");
    host.ctrl.setValue("ab");
    host.ctrl.setValue("abc");
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(host.calls).toEqual([["abc", ["existing"]]]);
  }));

  it("drops stale responses that arrive after a newer switch", fakeAsync(() => {
    fixture.detectChanges();
    host.calls.length = 0;
    host.ctrl.setValue("first");
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(host.calls.length).toBe(1);
    host.ctrl.setValue("second");
    tick(TAG_SUGGESTION_DEBOUNCE_MS);
    expect(host.calls.length).toBe(2);
    host.loadSubjects[0].next(["stale"]);
    host.loadSubjects[1].next(["fresh"]);
    expect(host.results).toEqual([["fresh"]]);
  }));

  it("stops updating suggestions after destroy", fakeAsync(() => {
    fixture.detectChanges();
    host.calls.length = 0;
    fixture.destroy();
    host.ctrl.setValue("after-destroy");
    tick(TAG_SUGGESTION_DEBOUNCE_MS + 10);
    expect(host.calls).toEqual([]);
    expect(host.results).toEqual([]);
  }));
});
