import { Component, inject, OnInit } from "@angular/core";
import { ActivatedRoute, Router } from "@angular/router";
import { Apollo } from "apollo-angular";
import * as generated from "../graphql/generated";
import { GraphQLModule } from "../graphql/graphql.module";
import { AppModule } from "../app.module";
import { DocumentTitleComponent } from "../layout/document-title.component";
import { TorrentContentComponent } from "./torrent-content.component";
import { contentTypeInfo } from "./content-types";
import { TorrentChipsComponent } from "./torrent-chips.component";

/**
 * 种子永久链接组件
 * 用于通过信息哈希直接访问特定种子的详细信息页面
 */
@Component({
  selector: "app-torrent-permalink",  // 组件选择器
  standalone: true,                   // 独立组件
  imports: [                          // 导入的模块和组件
    AppModule,
    GraphQLModule,
    TorrentContentComponent,
    TorrentChipsComponent,
    DocumentTitleComponent,
  ],
  templateUrl: "./torrent-permalink.component.html",  // 模板文件路径
  styleUrl: "./torrent-permalink.component.scss",     // 样式文件路径
})
export class TorrentPermalinkComponent implements OnInit {
  private route = inject(ActivatedRoute);  // 路由服务
  private router = inject(Router);         // 路由器服务
  private apollo = inject(Apollo);         // Apollo GraphQL客户端
  torrentContent: generated.TorrentContent | undefined;  // 种子内容数据

  /**
   * 组件初始化
   * 从路由参数中获取信息哈希并加载种子数据
   */
  ngOnInit() {
    this.route.paramMap.subscribe((params) => {
      const infoHash = params.get("infoHash");  // 从路由参数获取信息哈希
      // 验证信息哈希格式（40位十六进制字符串）
      if (typeof infoHash !== "string" || !/^[0-9a-f]{40}$/.test(infoHash)) {
        return this.notFound();  // 格式无效则跳转到404页面
      }
      this.apollo
        .query<
          generated.TorrentContentSearchQuery,
          generated.TorrentContentSearchQueryVariables
        >({
          query: generated.TorrentContentSearchDocument,  // GraphQL查询文档
          variables: {
            input: {
              infoHashes: [infoHash],  // 查询指定信息哈希的种子
            },
          },
          fetchPolicy: "no-cache",  // 不使用缓存
        })
        .subscribe((result) => {
          const items = result.data.torrentContent.search.items;
          if (items.length === 0) {
            return this.notFound();  // 没有找到种子则跳转到404页面
          }
          this.torrentContent = items[0];  // 设置种子内容数据
        });
    });
  }

  /**
   * 跳转到404页面
   * 当种子不存在或信息哈希无效时调用
   */
  private notFound() {
    void this.router.navigate(["/not-found"], {
      skipLocationChange: true,  // 不改变浏览器地址栏的URL
    });
  }

  protected readonly contentTypeInfo = contentTypeInfo;  // 内容类型信息工具函数
}
