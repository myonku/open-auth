# MongoDB 头像存储

当前集合 avatar_blob 只保存头像对象。每张图以一个文档存储，图片和元信息同时写入。UUID 采用 BSON UUID 子类型 4，图片采用普通 BSON 二进制。头像上限 1 MiB，单文档可承载。通用附件存储留待后续设计。

## 初始化

本地 Compose 首次创建数据卷时执行 [001_avatar.js](001_avatar.js)，默认开发库名为 `open_auth`。本地 `setup.ps1` 在指定的 MongoDB 库补齐头像集合及配对设置。生产先升级配对 MySQL 库，再由迁移身份准备同一环境的 MongoDB 库。

1. 在目标 MongoDB 库首次执行 [001_avatar.js](001_avatar.js)。升级时确认已有 `avatar_blob` 集合和校验规则。
2. 从正确的 MySQL 得到 `SELECT BIN_TO_UUID(dataset_id) FROM avatar_storage_owner WHERE singleton=1` 的值。在同一个 `mongosh` 脚本中声明 `const avatarDatasetId = '该 UUID'` 后执行 [002_avatar_storage_owner.js](002_avatar_storage_owner.js)。核对两端归属值一致。脚本可重跑，既有配对冲突会拒绝更新。
3. MySQL 运行账号对 `avatar_storage_owner` 只读。MongoDB 运行账号可读 `avatar_storage_owner` 并读取、插入和清理 `avatar_blob`。跨环境复制或恢复时先核对配对和引用，再开放头像写入及清理。

## 可见性与恢复

1. 身份模块先完成本人的访问校验和图片重编码，再以新 blob_id 持久写入 MongoDB。对象采用不可变写入并等待持久确认。
2. MySQL 事务锁定当前账号及头像版本，复核会话、权限和冲突。有效时更新 blob_id，并一并写审计和操作回执。MongoDB 写失败时不改变当前头像，MySQL 回滚后新对象不对外可见。
3. 读取使用账号当前引用并核对 Mongo 对象的归属账号。缺少对象或 MongoDB 故障时使用默认图，服务记录降级。清除只需提交空引用和新版本。
4. 上传和清理前核对 MySQL 数据集与 MongoDB 标记。清理只处理本数据集写入且超过 24 小时的对象，并在删除前查验 MySQL 当前引用。配对不匹配、标记缺失或存储不可用时暂停清理。升级前无归属标记的对象保留，按当前账号引用继续读取。头像恢复失败时认证及准入继续可用。

MySQL 结构和迁移约定见[数据库基线](../README.md)。
