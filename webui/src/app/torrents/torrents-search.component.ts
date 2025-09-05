import {
  ChangeDetectionStrategy,
  Component,
  inject,
  OnDestroy,
  OnInit,
} from "@angular/core";
import { ActivatedRoute, Params, Router } from "@angular/router";
import {
  BehaviorSubject,
  combineLatestWith,
  Observable,
  Subscription,
} from "rxjs";
import { map } from "rxjs/operators";
import { TranslocoService } from "@jsverse/transloco";
import { FormControl } from "@angular/forms";
import { SelectionModel } from "@angular/cdk/collections";
import { Apollo } from "apollo-angular";
import { ErrorsService } from "../errors/errors.service";
import { GraphQLModule } from "../graphql/graphql.module";
import { PaginatorComponent } from "../paginator/paginator.component";
import { BreakpointsService } from "../layout/breakpoints.service";
import * as generated from "../graphql/generated";
import { intParam, stringListParam, stringParam } from "../util/query-string";
import { AppModule } from "../app.module";
import { DocumentTitleComponent } from "../layout/document-title.component";
import { IntEstimatePipe } from "../pipes/int-estimate.pipe";
import { TorrentsBulkActionsComponent } from "./torrents-bulk-actions.component";
import { contentTypeList, contentTypeMap } from "./content-types";
import {
  allColumns,
  compactColumns,
  TorrentsTableComponent,
} from "./torrents-table.component";
import {
  emptyResult,
  TorrentsSearchDatasource,
} from "./torrents-search.datasource";
import {
  ContentTypeSelection,
  defaultOrderBy,
  FacetInfo,
  facets,
  inactiveFacet,
  isDefaultOrdering,
  orderByOptions,
  OrderBySelection,
  TorrentSearchControls,
  TorrentSelection,
  TorrentsSearchController,
  TorrentTab,
  torrentTabNames,
  TorrentTabSelection,
} from "./torrents-search.controller";

/**
 * 种子搜索组件
 * 主搜索页面组件，提供种子搜索、筛选、分页和批量操作功能
 */
@Component({
  selector: "app-torrents-search",  // 组件选择器
  templateUrl: "./torrents-search.component.html",  // 模板文件路径
  styleUrl: "./torrents-search.component.scss",     // 样式文件路径
  standalone: true,               // 独立组件
  imports: [                      // 导入的模块和组件
    AppModule,
    DocumentTitleComponent,
    GraphQLModule,
    PaginatorComponent,
    TorrentsBulkActionsComponent,
    TorrentsTableComponent,
    IntEstimatePipe,
  ],
  changeDetection: ChangeDetectionStrategy.OnPush,  // 变更检测策略
})
export class TorrentsSearchComponent implements OnInit, OnDestroy {
  private route = inject(ActivatedRoute);  // 路由服务
  private router = inject(Router);         // 路由器服务
  private apollo = inject(Apollo);         // Apollo GraphQL客户端
  private errorsService = inject(ErrorsService);  // 错误处理服务
  private transloco = inject(TranslocoService);  // 国际化服务
  breakpoints = inject(BreakpointsService);  // 响应式断点服务

  dataSource: TorrentsSearchDatasource;  // 搜索数据源

  controller: TorrentsSearchController;  // 搜索控制器

  controls = initControls;  // 控制参数初始值

  contentTypes = contentTypeList;  // 内容类型列表
  orderByOptions = orderByOptions;  // 排序选项

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  facets$: Observable<FacetInfo<any, any>[]>;  // 分面信息可观察对象

  allColumns = allColumns;  // 所有列定义
  compactColumns = compactColumns;  // 紧凑模式列定义

  queryString = new FormControl("");  // 查询字符串输入框

  result = emptyResult;  // 搜索结果

  multiSelection = new SelectionModel<string>(true, []);  // 多选模型

  private selectedItemsSubject = new BehaviorSubject<
    generated.TorrentContent[]
  >([]);  // 选中项主题
  selectedItems$ = this.selectedItemsSubject.asObservable();  // 选中项可观察对象

  private subscriptions = Array<Subscription>();  // 订阅列表

  constructor() {
    this.controller = new TorrentsSearchController(this.controls);  // 初始化控制器
    this.dataSource = new TorrentsSearchDatasource(  // 初始化数据源
      this.apollo,
      this.errorsService,
      this.controller.params$,
    );
    this.subscriptions.push(
      this.controller.controls$.subscribe((ctrl) => {
        this.controls = ctrl;  // 订阅控制参数变化
      }),
    );
    this.facets$ = this.controller.controls$.pipe(  // 分面信息计算
      combineLatestWith(this.dataSource.result$),
      map(([controls, result]) =>
        facets.map((f) => ({
          ...f,
          ...f.extractInput(controls.facets),  // 提取分面输入
          relevant:
            !f.contentTypes ||
            !!(
              controls.contentType &&
              controls.contentType !== "null" &&
              f.contentTypes.includes(controls.contentType)  // 判断分面是否相关
            ),
          aggregations: f
            .extractAggregations(result.aggregations)  // 提取聚合数据
            .map((agg) => ({
              ...agg,
              label: f.resolveLabel(agg, this.transloco),  // 解析标签
            })),
        })),
      ),
    );
    this.subscriptions.push(
      this.dataSource.result$.subscribe((result) => {
        this.result = result;  // 更新搜索结果
        const infoHashes = new Set(
          result.items.map(({ infoHash }) => infoHash),  // 获取所有信息哈希
        );
        this.multiSelection.deselect(  // 取消选择不存在的项
          ...this.multiSelection.selected.filter(
            (infoHash) => !infoHashes.has(infoHash),
          ),
        );
      }),
    );
  }

  /**
   * 组件初始化
   * 设置路由参数订阅和控制器订阅
   */
  ngOnInit(): void {
    this.subscriptions.push(
      this.route.queryParams.subscribe((params) => {
        this.queryString.setValue(stringParam(params, "query") ?? null);  // 设置查询字符串
        this.controller.update(() => paramsToControls(params));  // 更新控制器
      }),
      this.controller.controls$.subscribe((ctrl) => {
        void this.router.navigate([], {  // 更新URL参数
          relativeTo: this.route,
          queryParams: controlsToParams(ctrl),
          queryParamsHandling: "replace",
        });
      }),
      this.multiSelection.changed.subscribe((selection) => {
        const infoHashes = new Set(selection.source.selected);  // 获取选中项哈希
        this.selectedItemsSubject.next(
          this.result.items.filter((i) => infoHashes.has(i.infoHash)),  // 过滤选中项
        );
      }),
    );
  }

  /**
   * 组件销毁
   * 取消所有订阅
   */
  ngOnDestroy() {
    this.subscriptions.forEach((subscription) => subscription.unsubscribe());  // 取消订阅
    this.subscriptions = new Array<Subscription>();  // 重置订阅列表
  }
}

const defaultLimit = 20;  // 默认每页显示数量

/**
 * 初始化控制参数
 * 搜索组件的默认控制参数配置
 */
const initControls: TorrentSearchControls = {
  page: 1,              // 初始页码
  limit: defaultLimit,  // 每页显示数量
  contentType: null,    // 内容类型筛选（初始为null，表示所有类型）
  orderBy: defaultOrderBy,  // 默认排序方式
  facets: {             // 分面筛选配置
    genre: inactiveFacet,           // 类型分面
    language: inactiveFacet,        // 语言分面
    fileType: inactiveFacet,        // 文件类型分面
    torrentSource: inactiveFacet,   // 种子来源分面
    torrentTag: inactiveFacet,      // 种子标签分面
    videoResolution: inactiveFacet, // 视频分辨率分面
    videoSource: inactiveFacet,     // 视频来源分面
  },
};

/**
 * 将URL参数转换为控制参数
 * @param params - URL参数对象
 * @returns 控制参数对象
 */
const paramsToControls = (params: Params): TorrentSearchControls => {
  const queryString = stringParam(params, "query");  // 查询字符串
  const activeFacets = stringListParam(params, "facets");  // 激活的分面
  let selectedTorrent: TorrentSelection | undefined;  // 选中的种子
  const selectedTorrentParam = stringParam(params, "torrent");  // 选中的种子参数
  if (selectedTorrentParam) {
    let torrentTabSelection: TorrentTabSelection;  // 种子标签页选择
    const strTab = stringParam(params, "tab");  // 标签页参数
    if (torrentTabNames.includes(strTab as TorrentTab)) {
      torrentTabSelection = strTab as TorrentTab;  // 有效的标签页
    }
    selectedTorrent = {
      infoHash: selectedTorrentParam,  // 种子信息哈希
      tab: torrentTabSelection,        // 标签页选择
    };
  }
  return {
    queryString,  // 查询字符串
    orderBy: orderByParam(params, !!queryString),  // 排序方式
    contentType: contentTypeParam(params),  // 内容类型
    limit: intParam(params, "limit") ?? defaultLimit,  // 每页数量
    page: intParam(params, "page") ?? 1,  // 当前页码
    selectedTorrent,  // 选中的种子
    facets: facets.reduce<TorrentSearchControls["facets"]>((acc, facet) => {
      const active = activeFacets?.includes(facet.key) ?? false;  // 分面是否激活
      const filter = stringListParam(params, facet.key);  // 分面筛选值
      return facet.patchInput(acc, {  // 更新分面输入
        active,
        filter,
      });
    }, initControls.facets),  // 初始分面配置
  };
};

/**
 * 将控制参数转换为URL参数
 * @param ctrl - 控制参数对象
 * @returns URL参数对象
 */
const controlsToParams = (ctrl: TorrentSearchControls): Params => {
  let page: number | undefined = ctrl.page;  // 页码
  let limit: number | undefined = ctrl.limit;  // 每页数量
  if (page === 1) {
    page = undefined;  // 第一页时不显示页码参数
  }
  if (limit === defaultLimit) {
    limit = undefined;  // 默认数量时不显示限制参数
  }
  const orderBy = isDefaultOrdering(ctrl) ? undefined : ctrl.orderBy;  // 排序方式
  let desc: string | undefined;  // 降序标志
  if (orderBy) {
    desc = orderBy.descending ? "1" : "0";  // 转换为字符串格式
  }
  return {
    query: ctrl.queryString ? encodeURIComponent(ctrl.queryString) : undefined,  // 编码查询字符串
    page,        // 页码
    limit,       // 每页数量
    content_type: ctrl.contentType,  // 内容类型
    order: orderBy?.field,  // 排序字段
    desc,        // 排序方向
    ...(ctrl.selectedTorrent  // 选中的种子信息
      ? {
          torrent: ctrl.selectedTorrent.infoHash,  // 种子哈希
          tab: ctrl.selectedTorrent.tab ?? undefined,  // 标签页
        }
      : {}),
    ...flattenFacets(ctrl.facets),  // 扁平化的分面信息
  };
};

/**
 * 从URL参数中提取内容类型
 * @param params - URL参数对象
 * @returns 内容类型选择
 */
const contentTypeParam = (params: Params): ContentTypeSelection => {
  const str = stringParam(params, "content_type");  // 内容类型参数
  return str && str in contentTypeMap ? (str as ContentTypeSelection) : null;  // 验证并返回有效类型
};

/**
 * 从URL参数中提取排序方式
 * @param params - URL参数对象
 * @param hasQuery - 是否有查询字符串
 * @returns 排序方式选择
 */
const orderByParam = (params: Params, hasQuery: boolean): OrderBySelection => {
  let desc: boolean | null = null;  // 降序标志
  const strDesc = stringParam(params, "desc");  // 降序参数
  if (strDesc === "1") {
    desc = true;  // 降序
  } else if (strDesc === "0") {
    desc = false;  // 升序
  }
  const field = stringParam(params, "order");  // 排序字段
  for (const opt of orderByOptions) {
    if (opt.field === field) {
      return {
        field,
        descending: desc ?? opt.descending,  // 使用参数值或默认值
      };
    }
  }
  return {
    field: hasQuery ? "relevance" : "published_at",  // 默认字段：有查询时用相关性，无查询时用发布时间
    descending: desc ?? true,  // 默认降序
  };
};

/**
 * 扁平化分面信息
 * 将分面控制参数转换为URL参数格式
 * @param ctrl - 分面控制参数
 * @returns 扁平化的URL参数对象
 */
const flattenFacets = (
  ctrl: TorrentSearchControls["facets"],
): Record<string, unknown> => {
  const [activeFacets, filters] = facets.reduce<
    [string[], Record<string, string[]>]
  >(
    (acc, f) => {
      const input = f.extractInput(ctrl);  // 提取分面输入
      if (input.active) {
        return [
          [...acc[0], f.key],  // 添加激活的分面键
          input.filter
            ? {
                ...acc[1],
                [f.key]: input.filter,  // 添加分面筛选值
              }
            : acc[1],
        ];
      } else {
        return acc;  // 非激活分面保持不变
      }
    },
    [[], {}],  // 初始值：空激活分面列表和空筛选器对象
  );
  return {
    facets: activeFacets.length ? activeFacets.join(",") : undefined,  // 激活分面字符串
    ...Object.fromEntries(
      Object.entries(filters).map(([k, values]) => [
        k,
        encodeURIComponent(values.join(",")),  // 编码筛选值
      ]),
    ),
  };
};
