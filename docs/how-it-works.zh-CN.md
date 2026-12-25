# 工作原理

[English](how-it-works.md) · [全部文档](README.zh-CN.md)

Codex 把每段会话写成一个日志文件，同样的指令、文件内容和工具输出会出现在很多个日志里。CodexFold 把这些内容只存一份，再通过一个小型文件系统，让 Codex 在原来的路径上读到完整的文件。

## 怎么折

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/how-dark.svg">
<img src="images/how-light.svg" width="100%" alt="三段会话里有同样的内容，每块只存一份，接着聊的新内容接在最后">
</picture>

1. 会话闲置满一小时，CodexFold 就把文件切成小块。切在哪里由内容决定，所以前面多了几行字，后面相同的内容照样能对上。
2. 每一块按内容算出 SHA-256。库里有了就记下引用，没有才存进去，再一起压缩。
3. 每个文件留一张清单，记着它由哪些块、按什么顺序拼成。

单独压缩一个文件，只能省下这个文件自己的重复；折叠还能省下不同会话之间的重复。两者的对比见[首页](../README.zh-CN.md#折好了照样用)。

## 怎么读

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/read-dark.svg">
<img src="images/read-light.svg" width="100%" alt="整个文件里只有被读到的那一段会解开">
</picture>

Codex 读文件的哪一段，就只解开那一段，不用先还原整个文件，也不会在磁盘上留下解开的副本。文件名、大小和内容都和折之前一样。

## 怎么写

- **接着聊**：新内容接在折好的部分后面，按原样保存。折好的部分不动，不用先解开。
- **改前面的内容**：先把整个文件完整写回，再改。Codex 接着聊时不会走到这一步。
- **归档、改名、删除**：和普通文件夹一样，不需要重新折。

后来接上的新内容目前不会再折一次，一直按原样存着。

## 为什么 Codex 更新了也不怕

CodexFold 只看字节。它不根据文件名、格式或内容做判断，也不读 Codex 的数据库。没见过的格式也照样能折、照样能还原。

想知道更细的设计和考虑过的其他做法，看[架构](dev/architecture.md)（英文）。
