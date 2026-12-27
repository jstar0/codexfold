import Foundation
import FSKit

// Xcode 26 does not know these interfaces. Built with it, the module uses the
// ones of macOS 26 everywhere.
#if compiler(>=6.4)

/// Passes the requests of macOS 27 and later on to the volume.
@available(macOS 27.0, *)
final class CodexFoldHandlerVolume: CodexFoldVolume, FSVolume.Handler, FSVolume.ReadWriteHandler, FSVolume.DataCacheHandler, FSVolume.XattrHandler {
    override var keepsNumbers: Bool { false }

    override func dropKernelCache(of item: CodexFoldItem, revoke: Bool, reason: String) {
        if let error = setCacheState(
            for: item,
            cacheMode: .none,
            coherencyType: .noCache,
            action: revoke ? .revoke : .invalidate
        ) {
            logger.error("\(reason, privacy: .public) cache drop failed: \(String(describing: error), privacy: .public)")
        }
    }

    private func answer<Result>(_ reply: (Result?, (any Error)?) -> Void, _ work: () throws -> Result?) {
        do {
            reply(try work(), nil)
        } catch {
            reply(nil, error)
        }
    }

    private func freeSpace() -> FSFreeSpace {
        guard let bytes = availableBytes() else { return .noUpdate }
        let freeSpace = FSFreeSpace()
        freeSpace.populate(bytes: bytes)
        return freeSpace
    }

    // FSKit on the running macOS dispatches activateWithOptions:replyHandler:
    // (FSVolume.Operations), while the current SDK's FSVolume.Handler names the
    // requirement activateVolume(options:replyHandler:). Satisfy the SDK here
    // and keep the runtime entry point on the legacy alias below.
    func activateVolume(
        options: FSTaskOptions,
        replyHandler: @escaping @Sendable (FSActivateResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) { FSActivateResult(rootItem: try activate()) }
    }

    // Legacy runtime alias: FSKit on the installed OS calls this selector.
    @objc(activateWithOptions:replyHandler:)
    func activateLegacy(
        options: FSTaskOptions,
        replyHandler: @escaping @Sendable (FSActivateResult?, (any Error)?) -> Void
    ) {
        activateVolume(options: options, replyHandler: replyHandler)
    }

    func deactivateVolume(options: FSDeactivateOptions, replyHandler: @escaping @Sendable ((any Error)?) -> Void) {
        deactivate()
        replyHandler(nil)
    }

    // Legacy runtime alias: FSKit on the installed OS calls this selector.
    @objc(deactivateWithOptions:replyHandler:)
    func deactivateLegacy(options: FSDeactivateOptions, replyHandler: @escaping @Sendable ((any Error)?) -> Void) {
        deactivateVolume(options: options, replyHandler: replyHandler)
    }

    func lookupItem(
        named name: FSFileName,
        in directory: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSLookupItemResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let found = try lookup(name, in: directory)
            return FSLookupItemResult(
                foundItem: found.item,
                itemName: FSFileName(string: found.entry.name),
                itemAttributes: attributes(for: found.entry)
            )
        }
    }

    func createItem(
        named name: FSFileName,
        type: FSItem.ItemType,
        in directory: FSItem,
        attributes newAttributes: FSItem.SetAttributesRequest,
        context: FSContext,
        replyHandler: @escaping (FSCreateItemResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let created = try create(name, type: type, in: directory, attributes: newAttributes)
            return FSCreateItemResult(
                newItem: created.item,
                newItemName: FSFileName(string: created.entry.name),
                newItemAttributes: attributes(for: created.entry),
                directoryAttributes: attributes(for: created.directory),
                freeSpace: freeSpace()
            )
        }
    }

    func createSymbolicLink(
        named name: FSFileName,
        in directory: FSItem,
        attributes: FSItem.SetAttributesRequest,
        linkContents: FSFileName,
        context: FSContext,
        replyHandler: @escaping (FSCreateSymlinkResult?, (any Error)?) -> Void
    ) {
        replyHandler(nil, POSIXError(.ENOTSUP))
    }

    func createLink(
        to item: FSItem,
        named name: FSFileName,
        in directory: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSCreateLinkResult?, (any Error)?) -> Void
    ) {
        replyHandler(nil, POSIXError(.ENOTSUP))
    }

    func renameItem(
        _ item: FSItem,
        inDirectory sourceDirectory: FSItem,
        named sourceName: FSFileName,
        to destinationName: FSFileName,
        inDirectory destinationDirectory: FSItem,
        overItem: FSItem?,
        context: FSContext,
        replyHandler: @escaping (FSRenameItemResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let renamed = try rename(
                item, named: sourceName, in: sourceDirectory,
                to: destinationName, in: destinationDirectory, over: overItem
            )
            return FSRenameItemResult(
                newName: FSFileName(string: renamed.item.name),
                renamedItemAttributes: attributes(for: renamed.item),
                sourceDirectoryAttributes: attributes(for: renamed.source),
                destinationDirectoryAttributes: attributes(for: renamed.destination),
                overItemAttributes: nil,
                freeSpace: freeSpace()
            )
        }
    }

    func removeItem(
        _ item: FSItem,
        named name: FSFileName,
        from directory: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSRemoveItemResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let removed = try remove(item, named: name, from: directory)
            return FSRemoveItemResult(
                itemAttributes: attributes(for: removed.item),
                directoryAttributes: attributes(for: removed.directory),
                freeSpace: freeSpace()
            )
        }
    }

    func getAttributes(
        _ desiredAttributes: FSItem.GetAttributesRequest,
        of item: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSGetAttributesResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) { FSGetAttributesResult(attributes: attributes(for: try entry(of: item))) }
    }

    func setAttributes(
        _ newAttributes: FSItem.SetAttributesRequest,
        on item: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSSetAttributesResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let entry = try change(newAttributes, on: item)
            return FSSetAttributesResult(attributes: attributes(for: entry), freeSpace: freeSpace())
        }
    }

    func enumerateDirectory(
        _ directory: FSItem,
        startingAt cookie: FSDirectoryCookie,
        verifier: FSDirectoryVerifier,
        attributes desiredAttributes: FSItem.GetAttributesRequest?,
        packer: FSDirectoryEntryPacker,
        context: FSContext,
        replyHandler: @escaping (FSEnumerateDirectoryResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            FSEnumerateDirectoryResult(verifier: try enumerate(
                directory, startingAt: cookie, verifier: verifier, attributes: desiredAttributes, packer: packer
            ).rawValue)
        }
    }

    func readSymbolicLink(
        _ item: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSReadSymlinkResult?, (any Error)?) -> Void
    ) {
        replyHandler(nil, POSIXError(.ENOTSUP))
    }

    func getXattr(
        named name: FSFileName,
        of item: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSGetXattrResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            guard let result = FSGetXattrResult(xattrValue: try xattr(name, of: item)) else { throw POSIXError(.EIO) }
            return result
        }
    }

    func setXattr(
        named name: FSFileName,
        to value: Data?,
        on item: FSItem,
        policy: FSVolume.SetXattrPolicy,
        context: FSContext,
        replyHandler: @escaping (FSSetXattrResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            try change(name, to: value, of: item, policy: policy)
            guard let result = FSSetXattrResult(freeSpace: freeSpace()) else { throw POSIXError(.EIO) }
            return result
        }
    }

    func listXattrs(
        of item: FSItem,
        context: FSContext,
        replyHandler: @escaping (FSListXattrsResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            guard let result = FSListXattrsResult(xattrNames: try xattrNames(of: item)) else { throw POSIXError(.EIO) }
            return result
        }
    }

    func read(
        from item: FSItem,
        at offset: off_t,
        length: Int,
        into buffer: FSMutableFileDataBuffer,
        replyHandler: @escaping (FSReadFileResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let read = try readFile(item, at: offset, length: length, into: buffer)
            return FSReadFileResult(bytesRead: read.count, itemAttributes: attributes(for: read.entry))
        }
    }

    func write(
        contents: Data,
        to item: FSItem,
        at offset: off_t,
        replyHandler: @escaping (FSWriteFileResult?, (any Error)?) -> Void
    ) {
        do {
            let written = try writeFile(item, contents: contents, at: offset)
            replyHandler(FSWriteFileResult(
                bytesWritten: written.count, itemAttributes: attributes(for: written.entry), freeSpace: freeSpace()
            ), nil)
            if written.cacheIsStale {
                dropKernelCache(of: written.item, revoke: true, reason: "normalized write")
            }
        } catch {
            replyHandler(nil, error)
        }
    }

    func open(
        _ item: FSItem,
        modes: FSVolume.OpenModes,
        cacheMode: FSVolume.DataCacheMode,
        context: FSContext,
        replyHandler: @escaping (FSOpenItemResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let mayCache = try openFile(item, writable: modes.contains(.write))
            return FSOpenItemResult(grantedCoherency: mayCache && cacheMode != .none ? .readCache : .noCache)
        }
    }

    func close(_ item: FSItem, context: FSContext, replyHandler: @escaping () -> Void) {
        closeFile(item)
        replyHandler()
    }

    func upgrade(
        _ item: FSItem,
        cacheMode: FSVolume.DataCacheMode,
        context: FSContext,
        replyHandler: @escaping (FSUpgradeItemResult?, (any Error)?) -> Void
    ) {
        answer(replyHandler) {
            let mayCache = try openFile(item, writable: cacheMode == .readWriteWithCache)
            return FSUpgradeItemResult(grantedCoherency: mayCache && cacheMode != .none ? .readCache : .noCache)
        }
    }
}

#endif
