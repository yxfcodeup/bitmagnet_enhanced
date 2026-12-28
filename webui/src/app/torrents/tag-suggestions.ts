import { DestroyRef } from "@angular/core";
import { takeUntilDestroyed } from "@angular/core/rxjs-interop";
import { FormControl } from "@angular/forms";
import {
  debounceTime,
  distinctUntilChanged,
  map,
  Observable,
  startWith,
  switchMap,
} from "rxjs";

/**
 * 标签建议请求的防抖时长（毫秒）。
 */
export const TAG_SUGGESTION_DEBOUNCE_MS = 250;

/**
 * 创建标签建议流：输入去除首尾空白，防抖 TAG_SUGGESTION_DEBOUNCE_MS 后
 * 去重，再用 switchMap 加载，保证过期响应不会覆盖新结果；订阅随
 * destroyRef 销毁自动取消，销毁后不再更新建议列表。
 *
 * 订阅时以当前输入值（空字符串为合法前缀，用于展示热门标签）立即触发
 * 一次，避免初次打开输入框时无建议、也不在每次按键重复发送。
 *
 * @param control 新标签输入框控制器
 * @param destroyRef 组件销毁引用
 * @param load 按前缀与排除项加载建议标签名
 * @param exclusions 读取当前排除项（已存在的标签）
 */
export function tagSuggestionStream(
  control: FormControl<string | null>,
  destroyRef: DestroyRef,
  load: (prefix: string, exclusions: string[]) => Observable<readonly string[]>,
  exclusions: () => string[],
): Observable<readonly string[]> {
  return control.valueChanges.pipe(
    startWith(control.value ?? ""),
    map((value) => (value ?? "").trim()),
    debounceTime(TAG_SUGGESTION_DEBOUNCE_MS),
    distinctUntilChanged(),
    switchMap((prefix) => load(prefix, exclusions())),
    takeUntilDestroyed(destroyRef),
  );
}
