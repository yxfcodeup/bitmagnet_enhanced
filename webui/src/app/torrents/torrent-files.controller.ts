import { BehaviorSubject, debounceTime, Observable } from "rxjs";
import * as generated from "../graphql/generated";
import { PageEvent } from "../paginator/paginator.types";

/**
 * 种子文件控制器
 * 管理种子文件查询的控制参数和变量，支持分页和防抖
 */
export class TorrentFilesController {
  private controlsSubject: BehaviorSubject<TorrentFilesControls>;  // 控制参数主题
  controls$: Observable<TorrentFilesControls>;                     // 控制参数可观察对象

  private variablesSubject: BehaviorSubject<generated.TorrentFilesQueryVariables>;  // 查询变量主题
  variables$: Observable<generated.TorrentFilesQueryVariables>;                     // 查询变量可观察对象

  /**
   * 构造函数
   * @param infoHash - 种子信息哈希
   */
  constructor(infoHash: string) {
    const ctrl: TorrentFilesControls = {
      infoHash,  // 种子哈希
      limit: 10,  // 每页限制
      page: 1,    // 当前页码
    };
    this.controlsSubject = new BehaviorSubject(ctrl);  // 初始化控制参数
    this.controls$ = this.controlsSubject.asObservable();
    // 添加防抖，避免频繁查询
    this.controls$.pipe(debounceTime(100)).subscribe((ctrl) => {
      const currentParams = this.variablesSubject.getValue();
      const nextParams = controlsToQueryVariables(ctrl);
      // 只有当参数真正改变时才更新
      if (JSON.stringify(currentParams) !== JSON.stringify(nextParams)) {
        this.variablesSubject.next(nextParams);
      }
    });
    this.variablesSubject = new BehaviorSubject(controlsToQueryVariables(ctrl));  // 初始化查询变量
    this.variables$ = this.variablesSubject.asObservable();
  }

  /**
   * 更新控制参数
   * @param fn - 更新控制参数的函数
   */
  update(fn: (c: TorrentFilesControls) => TorrentFilesControls) {
    const ctrl = this.controlsSubject.getValue();
    const next = fn(ctrl);
    // 只有当参数真正改变时才更新
    if (JSON.stringify(ctrl) !== JSON.stringify(next)) {
      this.controlsSubject.next(next);
    }
  }

  /**
   * 处理分页事件
   * @param event - 分页事件对象
   */
  handlePageEvent(event: PageEvent) {
    this.update((ctrl) => ({
      ...ctrl,
      limit: event.pageSize,  // 更新每页数量
      page: event.page,       // 更新当前页码
    }));
  }
}

/**
 * 种子文件控制参数类型
 */
export type TorrentFilesControls = {
  infoHash: string;  // 种子信息哈希
  limit: number;     // 每页显示数量
  page: number;      // 当前页码
};

/**
 * 将控制参数转换为GraphQL查询变量
 * @param ctrl - 控制参数
 * @returns GraphQL查询变量
 */
const controlsToQueryVariables = (
  ctrl: TorrentFilesControls,
): generated.TorrentFilesQueryVariables => ({
  input: {
    infoHashes: [ctrl.infoHash],  // 种子哈希数组
    limit: ctrl.limit,            // 查询限制
    page: ctrl.page,              // 查询页码
    totalCount: true,             // 是否返回总数
    hasNextPage: false,           // 是否有下一页
  },
});
