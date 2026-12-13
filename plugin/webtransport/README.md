# WebTransport 插件

通过WebTransport进行推拉流

## 插件引入
```go
    import (  _ "m7s.live/v5/plugin/webtransport" )
```

## 配置

```yaml
webtransport:
  listenaddr: :4433
  certfile: local.monibuca.com_bundle.pem
  keyfile: local.monibuca.com.key
```

## API接口

- `/play/[streamPath]` 用来播放
- `/push/[streamPath]` 用来推流

建立双向流后传输flv格式的数据

WebTransport 推流最多同时接收 128 个会话；每个 FLV tag 的数据长度不能超过 1 MiB，
FLV 头和每个 tag 必须在 30 秒内完整接收。超过限制的推流会被关闭。