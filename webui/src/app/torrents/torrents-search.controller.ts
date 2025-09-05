import { BehaviorSubject, debounceTime, Observable } from "rxjs";
import { TranslocoService } from "@jsverse/transloco";
import * as generated from "../graphql/generated";
import { PageEvent } from "../paginator/paginator.types";

/**
 * 分面输入类型
 * @template TValue - 筛选值类型
 */
export type FacetInput<TValue = unknown> = {
  active: boolean;      // 是否激活
  filter?: TValue[];    // 筛选值数组
};

/**
 * 内容类型选择
 * 可以是GraphQL内容类型、"null"字符串或null
 */
export type ContentTypeSelection = generated.ContentType | "null" | null;

/**
 * 种子标签页名称列表
 * 包含文件、标签、重新处理、删除等操作
 */
export const torrentTabNames = [
  "files",       // 文件标签页
  "tags",        // 标签标签页
  "reprocess",   // 重新处理标签页
  "delete",      // 删除标签页
] as const;

export type TorrentTab = (typeof torrentTabNames)[number];  // 种子标签页类型

export type TorrentTabSelection = TorrentTab | undefined;  // 标签页选择

/**
 * 种子选择类型
 * 包含种子信息哈希和选中的标签页
 */
export type TorrentSelection = {
  infoHash: string;           // 种子信息哈希
  tab: TorrentTabSelection;   // 选中的标签页
};

/**
 * 比较两个种子选择是否相同
 * @param a - 第一个种子选择
 * @param b - 第二个种子选择
 * @returns 是否相同
 */
const compareTorrentSelection = (
  a?: TorrentSelection,
  b?: TorrentSelection,
): boolean => {
  if (a && b) {
    return a.infoHash === b.infoHash && a.tab === b.tab;  // 比较哈希和标签页
  }
  return a === b;  // 都为undefined或null时返回true
};

/**
 * 种子搜索控制参数
 * 包含所有搜索相关的控制参数
 */
export type TorrentSearchControls = {
  limit: number;      // 每页显示数量
  page: number;       // 当前页码
  queryString?: string;  // 查询字符串
  contentType: ContentTypeSelection;  // 内容类型筛选
  orderBy: OrderBySelection;  // 排序方式
  facets: {           // 分面筛选配置
    genre: FacetInput<string>;  // 类型分面
    language: FacetInput<generated.Language>;  // 语言分面
    fileType: FacetInput<generated.FileType>;  // 文件类型分面
    torrentSource: FacetInput<string>;  // 种子来源分面
    torrentTag: FacetInput<string>;  // 种子标签分面
    videoResolution: FacetInput<generated.VideoResolution>;  // 视频分辨率分面
    videoSource: FacetInput<generated.VideoSource>;  // 视频来源分面
  };
  selectedTorrent?: TorrentSelection;  // 选中的种子
};

/**
 * 将控制参数转换为GraphQL查询变量
 * @param ctrl - 控制参数
 * @returns GraphQL查询变量
 */
const controlsToQueryVariables = (
  ctrl: TorrentSearchControls,
): generated.TorrentContentSearchQueryVariables => ({
  input: {
    queryString: ctrl.queryString,  // 查询字符串
    limit: ctrl.limit,              // 每页数量
    page: ctrl.page,                // 当前页码
    totalCount: true,               // 是否获取总计数
    hasNextPage: true,              // 是否获取是否有下一页
    orderBy: [ctrl.orderBy],        // 排序方式
    facets: {                       // 分面配置
      contentType: {
        aggregate: true,            // 是否聚合
        filter: ctrl.contentType
          ? [ctrl.contentType === "null" ? null : ctrl.contentType]  // 处理null值
          : undefined,              // 未选择时为undefined
      },
      genre: ctrl.facets.genre.active
        ? {
            aggregate: true,        // 类型分面聚合
            filter: ctrl.facets.genre.filter,  // 类型筛选
          }
        : undefined,                // 未激活时为undefined
      language: ctrl.facets.language.active
        ? {
            aggregate: ctrl.facets.language.active,  // 语言分面聚合
            filter: ctrl.facets.language.filter,     // 语言筛选
          }
        : undefined,                // 未激活时为undefined
      torrentFileType: ctrl.facets.fileType.active
        ? {
            aggregate: true,        // 文件类型分面聚合
            filter: ctrl.facets.fileType.filter,  // 文件类型筛选
          }
        : undefined,                // 未激活时为undefined
      torrentSource: ctrl.facets.torrentSource.active
        ? {
            aggregate: true,        // 种子来源分面聚合
            filter: ctrl.facets.torrentSource.filter,  // 种子来源筛选
          }
        : undefined,                // 未激活时为undefined
      torrentTag: ctrl.facets.torrentTag.active
        ? {
            aggregate: true,        // 种子标签分面聚合
            filter: ctrl.facets.torrentTag.filter,  // 种子标签筛选
          }
        : undefined,                // 未激活时为undefined
      videoResolution: ctrl.facets.videoResolution.active
        ? {
            aggregate: true,        // 视频分辨率分面聚合
            filter: ctrl.facets.videoResolution.filter,  // 视频分辨率筛选
          }
        : undefined,                // 未激活时为undefined
      videoSource: ctrl.facets.videoSource.active
        ? {
            aggregate: true,        // 视频来源分面聚合
            filter: ctrl.facets.videoSource.filter,  // 视频来源筛选
          }
        : undefined,                // 未激活时为undefined
    },
  },
});

/**
 * 非激活分面配置
 * 默认的分面状态
 */
export const inactiveFacet = {
  active: false,  // 未激活
};

/**
 * 种子搜索控制器
 * 管理搜索参数的状态和变化，处理各种搜索操作
 */
export class TorrentsSearchController {
  private controlsSubject: BehaviorSubject<TorrentSearchControls>;  // 控制参数主题
  controls$: Observable<TorrentSearchControls>;  // 控制参数可观察对象

  private paramsSubject: BehaviorSubject<generated.TorrentContentSearchQueryVariables>;  // 查询参数主题
  params$: Observable<generated.TorrentContentSearchQueryVariables>;  // 查询参数可观察对象

  private selectionSubject: BehaviorSubject<TorrentSelection | undefined>;  // 选择主题
  selection$: Observable<TorrentSelection | undefined>;  // 选择可观察对象

  /**
   * 构造函数
   * @param initialControls - 初始控制参数
   */
  constructor(initialControls: TorrentSearchControls) {
    this.controlsSubject = new BehaviorSubject(initialControls);  // 初始化控制参数
    this.controls$ = this.controlsSubject.asObservable();  // 创建可观察对象
    this.paramsSubject = new BehaviorSubject(
      controlsToQueryVariables(initialControls),  // 初始化查询参数
    );
    this.params$ = this.paramsSubject.asObservable();  // 创建查询参数可观察对象
    this.selectionSubject = new BehaviorSubject(
      initialControls.selectedTorrent,  // 初始化选择
    );
    this.selection$ = this.selectionSubject.asObservable();  // 创建选择可观察对象
    this.controls$.pipe(debounceTime(100)).subscribe((ctrl) => {  // 防抖订阅控制参数变化
      const nextParams = controlsToQueryVariables(ctrl);  // 转换为查询参数
      if (
        JSON.stringify(this.paramsSubject.getValue()) !==
        JSON.stringify(nextParams)  // 比较参数是否变化
      ) {
        this.paramsSubject.next(nextParams);  // 更新查询参数
      }
      if (
        !compareTorrentSelection(
          this.selectionSubject.getValue(),
          ctrl.selectedTorrent,  // 比较选择是否变化
        )
      ) {
        this.selectionSubject.next(ctrl.selectedTorrent);  // 更新选择
      }
    });
  }

  /**
   * 更新控制参数
   * @param fn - 更新函数
   */
  update(fn: (c: TorrentSearchControls) => TorrentSearchControls) {
    const ctrl = this.controlsSubject.getValue();  // 获取当前值
    const next = fn(ctrl);  // 应用更新函数
    if (JSON.stringify(ctrl) !== JSON.stringify(next)) {  // 检查是否有变化
      this.controlsSubject.next(next);  // 更新控制参数
    }
  }

  /**
   * 选择种子
   * @param infoHash - 种子信息哈希
   * @param tab - 标签页选择
   */
  selectTorrent(infoHash: string, tab?: TorrentTabSelection | null) {
    this.update((ctrl) => {
      if (tab === undefined) {
        tab = ctrl.selectedTorrent?.tab;  // 保持原有标签页
      } else if (tab === null) {
        tab = undefined;  // 清除标签页
      }
      return {
        ...ctrl,
        selectedTorrent: {
          infoHash,
          tab,
        },
      };
    });
  }

  /**
   * 选择内容类型
   * @param ct - 内容类型
   */
  selectContentType(ct: ContentTypeSelection) {
    this.update((ctrl) => ({
      ...ctrl,
      contentType: ct,  // 设置内容类型
      page: 1,          // 重置到第一页
      facets: {
        ...ctrl.facets,
        genre: matchesContentType(ct, genreFacet.contentTypes)  // 检查类型是否匹配
          ? ctrl.facets.genre
          : inactiveFacet,  // 不匹配则禁用分面
        videoResolution: matchesContentType(
          ct,
          videoResolutionFacet.contentTypes,  // 检查视频分辨率是否匹配
        )
          ? ctrl.facets.videoResolution
          : inactiveFacet,  // 不匹配则禁用分面
        videoSource: matchesContentType(ct, videoSourceFacet.contentTypes)  // 检查视频来源是否匹配
          ? ctrl.facets.videoSource
          : inactiveFacet,  // 不匹配则禁用分面
      },
    }));
  }

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  /**
   * 激活分面
   * @param def - 分面定义
   */
  activateFacet(def: FacetDefinition<any, any>) {
    this.update((ctrl) => ({
      ...ctrl,
      facets: def.patchInput(ctrl.facets, {  // 更新分面输入
        ...def.extractInput(ctrl.facets),    // 提取当前输入
        active: true,                        // 设置为激活状态
      }),
    }));
  }

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  /**
   * 停用分面
   * @param def - 分面定义
   */
  deactivateFacet(def: FacetDefinition<any, any>) {
    this.update((ctrl) => {
      const input = def.extractInput(ctrl.facets);  // 提取当前输入
      return {
        ...ctrl,
        page: input.filter ? 1 : ctrl.page,  // 有筛选值时重置页码
        facets: def.patchInput(ctrl.facets, {
          ...input,
          active: false,      // 设置为未激活状态
          filter: undefined,  // 清除筛选值
        }),
      };
    });
  }

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  /**
   * 激活筛选
   * @param def - 分面定义
   * @param filter - 筛选值
   */
  activateFilter(def: FacetDefinition<any, any>, filter: string) {
    this.update((ctrl) => {
      const input = def.extractInput(ctrl.facets);  // 提取当前输入
      return {
        ...ctrl,
        page: 1,  // 重置到第一页
        facets: def.patchInput(ctrl.facets, {
          ...input,
          filter: Array.from(  // 添加筛选值并去重排序
            new Set([...((input.filter as unknown[]) ?? []), filter]),
          ).sort(),
        }),
      };
    });
  }

  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  /**
   * 停用筛选
   * @param def - 分面定义
   * @param filter - 筛选值
   */
  deactivateFilter(def: FacetDefinition<any, any>, filter: string) {
    this.update((ctrl) => {
      const input = def.extractInput(ctrl.facets);  // 提取当前输入
      const nextFilter: string[] | undefined = input.filter?.filter(
        (value) => value !== filter,  // 过滤掉要停用的筛选值
      );
      return {
        ...ctrl,
        page: 1,  // 重置到第一页
        facets: def.patchInput(ctrl.facets, {
          ...input,
          filter: nextFilter?.length ? nextFilter : undefined,  // 更新筛选值
        }),
      };
    });
  }

  /**
   * 设置查询字符串
   * @param str - 查询字符串
   */
  setQueryString(str?: string | null) {
    str = str || undefined;  // 处理null/undefined
    this.update((ctrl) => {
      let orderBy = ctrl.orderBy;
      if (str) {
        if (str !== ctrl.queryString) {
          orderBy = defaultQueryOrderBy;  // 查询变化时使用查询默认排序
        }
      } else if (orderBy.field === "relevance") {
        orderBy = defaultOrderBy;  // 无查询时使用默认排序
      }
      return {
        ...ctrl,
        queryString: str,
        orderBy,
        page: str === ctrl.queryString ? ctrl.page : 1,  // 查询相同时保持页码
      };
    });
  }

  /**
   * 选择排序方式
   * @param field - 排序字段
   */
  selectOrderBy(field: generated.TorrentContentOrderByField) {
    const orderBy = {
      field,
      descending:
        orderByOptions.find((option) => option.field === field)?.descending ??  // 查找默认排序方向
        false,
    };
    this.update((ctrl) => ({
      ...ctrl,
      orderBy:
        orderBy.field !== "relevance" || ctrl.queryString  // 检查是否可以使用相关性排序
          ? orderBy
          : defaultOrderBy,
      page: 1,  // 重置到第一页
    }));
  }

  /**
   * 切换排序方向
   */
  toggleOrderByDirection() {
    this.update((ctrl) => ({
      ...ctrl,
      orderBy: {
        ...ctrl.orderBy,
        descending: !ctrl.orderBy.descending,  // 切换排序方向
      },
      page: 1,  // 重置到第一页
    }));
  }

  /**
   * 处理分页事件
   * @param event - 分页事件
   */
  handlePageEvent(event: PageEvent) {
    this.update((ctrl) => ({
      ...ctrl,
      limit: event.pageSize,  // 更新每页数量
      page: event.page,       // 更新当前页码
    }));
  }
}

export type FacetDefinition<T, _allowNull extends boolean = boolean> = {
  key: string;
  icon: string;
  contentTypes?: generated.ContentType[];
  allowNull: _allowNull;
  extractInput: (facets: TorrentSearchControls["facets"]) => FacetInput<T>;
  patchInput: (
    facets: TorrentSearchControls["facets"],
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    input: FacetInput<any>,
  ) => TorrentSearchControls["facets"];
  extractAggregations: (
    aggs: generated.TorrentContentSearchResult["aggregations"],
  ) => Array<Agg<T, _allowNull>>;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  resolveLabel: (agg: Agg<any, any>, t: TranslocoService) => string;
};

export const torrentSourceFacet: FacetDefinition<string, false> = {
  key: "torrent_source",
  icon: "mediation",
  allowNull: false,
  extractInput: (f) => f.torrentSource,
  patchInput: (f, i) => ({
    ...f,
    torrentSource: i,
  }),
  extractAggregations: (aggs) => aggs.torrentSource ?? [],
  resolveLabel: (agg) => agg.label,
};

export const torrentTagFacet: FacetDefinition<string, false> = {
  key: "torrent_tag",
  icon: "sell",
  allowNull: false,
  extractInput: (f) => f.torrentTag,
  patchInput: (f, i) => ({
    ...f,
    torrentTag: i,
  }),
  extractAggregations: (aggs) => aggs.torrentTag ?? [],
  resolveLabel: (agg) => agg.value as string,
};

export const fileTypeFacet: FacetDefinition<generated.FileType, false> = {
  key: "file_type",
  icon: "file_present",
  allowNull: false,
  extractInput: (f) => f.fileType,
  patchInput: (f, i) => ({
    ...f,
    fileType: i,
  }),
  extractAggregations: (aggs) => aggs.torrentFileType ?? [],
  resolveLabel: (agg, t) => t.translate(`file_types.${agg.value}`),
};

export const languageFacet: FacetDefinition<generated.Language, false> = {
  key: "language",
  icon: "translate",
  allowNull: false,
  extractInput: (f) => f.language,
  patchInput: (f, i) => ({
    ...f,
    language: i,
  }),
  extractAggregations: (aggs) => aggs.language ?? [],
  resolveLabel: (agg, t) => t.translate(`languages.${agg.value}`),
};

export const genreFacet: FacetDefinition<string, false> = {
  key: "genre",
  icon: "theater_comedy",
  allowNull: false,
  contentTypes: ["movie", "tv_show"],
  extractInput: (f) => f.genre,
  patchInput: (f, i) => ({
    ...f,
    genre: i,
  }),
  extractAggregations: (aggs) => aggs.genre ?? [],
  resolveLabel: (agg) => agg.label,
};

export const videoResolutionFacet: FacetDefinition<
  generated.VideoResolution,
  true
> = {
  key: "video_resolution",
  icon: "aspect_ratio",
  allowNull: true,
  contentTypes: ["movie", "tv_show", "xxx"],
  extractInput: (f) => f.videoResolution,
  patchInput: (f, i) => ({
    ...f,
    videoResolution: i,
  }),
  extractAggregations: (aggs) =>
    (aggs.videoResolution ?? []).map((agg) => ({
      ...agg,
      value: agg.value ?? null,
    })),
  resolveLabel: (agg) => (agg.value as string | undefined)?.slice(1) ?? "?",
};

export const videoSourceFacet: FacetDefinition<generated.VideoSource, true> = {
  key: "video_source",
  icon: "album",
  allowNull: true,
  contentTypes: ["movie", "tv_show", "xxx"],
  extractInput: (f) => f.videoSource,
  patchInput: (f, i) => ({
    ...f,
    videoSource: i,
  }),
  extractAggregations: (aggs) =>
    (aggs.videoSource ?? []).map((agg) => ({
      ...agg,
      value: (agg.value as generated.VideoSource | undefined) ?? null,
    })),
  resolveLabel: (agg) => (agg.value as string | undefined) ?? "?",
};

export const facets = [
  torrentSourceFacet,
  torrentTagFacet,
  fileTypeFacet,
  languageFacet,
  genreFacet,
  videoResolutionFacet,
  videoSourceFacet,
];

export type FacetValue<T = unknown, _allowNull extends boolean = true> =
  | T
  | (_allowNull extends true ? null : T);

export type Agg<T, _allowNull extends boolean> = {
  value: FacetValue<T, _allowNull>;
  label: string;
  count: number;
  isEstimate: boolean;
};

export type FacetInfo<
  T = unknown,
  _allowNull extends boolean = true,
> = FacetDefinition<_allowNull> & {
  relevant: boolean;
  active: boolean;
  filter?: Array<FacetValue<T, _allowNull>>;
  aggregations: Array<Agg<T, _allowNull>>;
};

export const orderByOptions: OrderBySelection[] = [
  {
    field: "relevance",
    descending: true,
  },
  {
    field: "published_at",
    descending: true,
  },
  {
    field: "updated_at",
    descending: true,
  },
  {
    field: "size",
    descending: true,
  },
  {
    field: "files_count",
    descending: true,
  },
  {
    field: "seeders",
    descending: true,
  },
  {
    field: "leechers",
    descending: true,
  },
  {
    field: "name",
    descending: false,
  },
];

export const defaultOrderBy = {
  field: "published_at" as const,
  descending: true,
};

export const defaultQueryOrderBy = {
  field: "relevance" as const,
  descending: true,
};

export type OrderBySelection = {
  field: generated.TorrentContentOrderByField;
  descending: boolean;
};

const matchesContentType = (
  selection: ContentTypeSelection,
  cts?: generated.ContentType[],
) => !cts || (selection && cts.includes(selection as generated.ContentType));

export const isDefaultOrdering = (ctrl: TorrentSearchControls): boolean => {
  if (!ctrl.orderBy.descending) {
    return false;
  }
  return (
    ctrl.orderBy.field === (ctrl.queryString ? "relevance" : "published_at")
  );
};
