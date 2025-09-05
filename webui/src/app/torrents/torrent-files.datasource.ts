import { CollectionViewer, DataSource } from "@angular/cdk/collections";
import { Apollo } from "apollo-angular";
import {
  BehaviorSubject,
  catchError,
  EMPTY,
  Observable,
  Subscription,
} from "rxjs";
import { map } from "rxjs/operators";
import { ErrorsService } from "../errors/errors.service";
import * as generated from "../graphql/generated";

/**
 * 空结果常量
 * 用于初始化数据源时的默认空结果
 */
const emptyResult = {
  items: [],        // 空文件项数组
  hasNextPage: false,  // 没有下一页
  totalCount: 0,    // 总数为0
  aggregations: {   // 聚合数据
    queue: [],
    status: [],
  },
};

/**
 * 种子文件数据源接口
 * 扩展了Angular CDK的DataSource接口，提供文件数据管理功能
 */
export interface ITorrentFilesDatasource
  extends DataSource<generated.TorrentFile> {
  loading$: Observable<boolean>;  // 加载状态可观察对象
  result$: Observable<generated.TorrentFilesQueryResult>;  // 查询结果可观察对象
  result: generated.TorrentFilesQueryResult;  // 当前查询结果
  items$: Observable<generated.TorrentFile[]>;  // 文件项可观察对象
}

/**
 * 多文件种子数据源
 * 用于处理包含多个文件的种子的数据加载和分页
 */
export class TorrentFilesDatasource implements ITorrentFilesDatasource {
  private currentRequest = new BehaviorSubject(0);  // 当前请求计数器
  private currentSubscription?: Subscription;       // 当前订阅

  private loadingSubject = new BehaviorSubject(false);  // 加载状态主题
  public loading$ = this.loadingSubject.asObservable(); // 加载状态可观察对象

  public result: generated.TorrentFilesQueryResult = emptyResult;  // 当前结果
  private resultSubject =
    new BehaviorSubject<generated.TorrentFilesQueryResult>(this.result);  // 结果主题
  public result$ = this.resultSubject.asObservable();  // 结果可观察对象

  public items$ = this.resultSubject.pipe(map((result) => result.items));  // 文件项可观察对象

  /**
   * 构造函数
   * @param apollo - Apollo GraphQL客户端
   * @param errorsService - 错误处理服务
   * @param queryVariables - 查询变量可观察对象
   */
  constructor(
    private apollo: Apollo,
    private errorsService: ErrorsService,
    queryVariables: Observable<generated.TorrentFilesQueryVariables>,
  ) {
    queryVariables.subscribe(
      (variables: generated.TorrentFilesQueryVariables) => {
        this.loadResult(variables);  // 订阅查询变量变化并加载结果
      },
    );
    this.resultSubject.subscribe((result) => {
      this.result = result;  // 订阅结果变化
    });
  }

  /**
   * 连接数据源到集合查看器
   * @param _ - 集合查看器（未使用）
   * @returns 文件项可观察对象
   */
  connect({}: CollectionViewer): Observable<generated.TorrentFile[]> {
    return this.items$;
  }

  /**
   * 断开数据源连接
   */
  disconnect(): void {
    this.resultSubject.complete();  // 完成结果主题
  }

  /**
   * 加载查询结果
   * @param variables - GraphQL查询变量
   */
  private loadResult(variables: generated.TorrentFilesQueryVariables): void {
    if (this.currentSubscription) {
      this.currentSubscription.unsubscribe();  // 取消之前的订阅
      this.currentSubscription = undefined;
    }
    this.loadingSubject.next(true);  // 设置加载状态为true
    const currentRequest = this.currentRequest.getValue() + 1;  // 递增请求计数器
    this.currentRequest.next(currentRequest);
    const result = this.apollo
      .query<generated.TorrentFilesQuery, generated.TorrentFilesQueryVariables>(
        {
          query: generated.TorrentFilesDocument,  // GraphQL查询文档
          variables,                             // 查询变量
          fetchPolicy: "no-cache",               // 不使用缓存
        },
      )
      .pipe(map((r) => r.data.torrent.files))  // 映射响应数据
      .pipe(
        catchError((err: Error) => {
          this.errorsService.addError(
            `Error loading item results: ${err.message}`,  // 错误处理
          );
          return EMPTY;
        }),
      );
    this.currentSubscription = result.subscribe((r) => {
      // 只处理最新的请求结果
      if (currentRequest === this.currentRequest.getValue()) {
        this.loadingSubject.next(false);  // 设置加载状态为false
        this.resultSubject.next(r);       // 发布新结果
      }
    });
  }
}

/**
 * 单文件种子数据源
 * 用于处理只包含单个文件的种子的数据，无需网络请求
 */
export class TorrentFilesSingleDatasource implements ITorrentFilesDatasource {
  private file: generated.TorrentFile;  // 单个文件对象

  loading$ = new BehaviorSubject(false).asObservable();  // 总是返回false的加载状态
  result: generated.TorrentFilesQueryResult;             // 查询结果
  result$: Observable<generated.TorrentFilesQueryResult>;  // 结果可观察对象
  items$: Observable<generated.TorrentFile[]>;           // 文件项可观察对象

  /**
   * 构造函数
   * @param torrent - 种子对象
   */
  constructor(private torrent: generated.Torrent) {
    this.file = {
      infoHash: torrent.infoHash,    // 种子哈希
      index: 0,                      // 文件索引
      path: torrent.name,            // 文件路径（使用种子名称）
      size: torrent.size,            // 文件大小
      fileType: torrent.fileType,    // 文件类型
      extension: torrent.extension,  // 文件扩展名
      createdAt: torrent.createdAt,  // 创建时间
      updatedAt: torrent.updatedAt,  // 更新时间
    };
    this.result = {
      hasNextPage: false,      // 没有下一页
      items: [this.file],      // 单个文件项
      totalCount: 1,           // 总数为1
    };
    this.result$ = new BehaviorSubject(this.result).asObservable();  // 结果可观察对象
    this.items$ = new BehaviorSubject([this.file]).asObservable();   // 文件项可观察对象
  }

  /**
   * 连接数据源到集合查看器
   * @param _ - 集合查看器（未使用）
   * @returns 文件项可观察对象
   */
  connect({}: CollectionViewer): Observable<generated.TorrentFile[]> {
    return this.items$;
  }

  /**
   * 断开数据源连接
   */
  disconnect(): void {}
}
