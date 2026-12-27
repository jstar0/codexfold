import Foundation
import FSKit

/// Passes the requests of macOS 26 on to the volume. That version has no way to
/// take content back from the kernel: `dropKernelCache` does nothing here.
final class CodexFoldOperationsVolume: CodexFoldVolume, FSVolume.Operations, FSVolume.OpenCloseOperations, FSVolume.ReadWriteOperations, FSVolume.XattrOperations {
    var xattrOperationsInhibited = false
    var isOpenCloseInhibited = false
    private let listings = DirectoryListings<WireEntry>()

    func activate(options: FSTaskOptions, replyHandler: @escaping (FSItem?, (any Error)?) -> Void) {
        do {
            replyHandler(try activate(), nil)
        } catch {
            replyHandler(nil, error)
        }
    }

    func deactivate(options: FSDeactivateOptions, replyHandler: @escaping ((any Error)?) -> Void) {
        deactivate()
        replyHandler(nil)
    }

    func lookupItem(
        named name: FSFileName,
        inDirectory directory: FSItem,
        replyHandler: @escaping (FSItem?, FSFileName?, (any Error)?) -> Void
    ) {
        do {
            let found = try lookup(name, in: directory)
            replyHandler(found.item, FSFileName(string: found.entry.name), nil)
        } catch {
            replyHandler(nil, nil, error)
        }
    }

    func createItem(
        named name: FSFileName,
        type: FSItem.ItemType,
        inDirectory directory: FSItem,
        attributes newAttributes: FSItem.SetAttributesRequest,
        replyHandler: @escaping (FSItem?, FSFileName?, (any Error)?) -> Void
    ) {
        do {
            let created = try create(name, type: type, in: directory, attributes: newAttributes)
            replyHandler(created.item, FSFileName(string: created.entry.name), nil)
        } catch {
            replyHandler(nil, nil, error)
        }
    }

    func createSymbolicLink(
        named name: FSFileName,
        inDirectory directory: FSItem,
        attributes newAttributes: FSItem.SetAttributesRequest,
        linkContents contents: FSFileName,
        replyHandler: @escaping (FSItem?, FSFileName?, (any Error)?) -> Void
    ) {
        replyHandler(nil, nil, POSIXError(.ENOTSUP))
    }

    func createLink(
        to item: FSItem,
        named name: FSFileName,
        inDirectory directory: FSItem,
        replyHandler: @escaping (FSFileName?, (any Error)?) -> Void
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
        replyHandler: @escaping (FSFileName?, (any Error)?) -> Void
    ) {
        do {
            let renamed = try rename(
                item, named: sourceName, in: sourceDirectory,
                to: destinationName, in: destinationDirectory, over: overItem
            )
            replyHandler(FSFileName(string: renamed.item.name), nil)
        } catch {
            replyHandler(nil, error)
        }
    }

    func removeItem(
        _ item: FSItem,
        named name: FSFileName,
        fromDirectory directory: FSItem,
        replyHandler: @escaping ((any Error)?) -> Void
    ) {
        answer(replyHandler) { _ = try remove(item, named: name, from: directory) }
    }

    func getAttributes(
        _ desiredAttributes: FSItem.GetAttributesRequest,
        of item: FSItem,
        replyHandler: @escaping (FSItem.Attributes?, (any Error)?) -> Void
    ) {
        do {
            replyHandler(attributes(for: try entry(of: item)), nil)
        } catch {
            replyHandler(nil, error)
        }
    }

    func setAttributes(
        _ newAttributes: FSItem.SetAttributesRequest,
        on item: FSItem,
        replyHandler: @escaping (FSItem.Attributes?, (any Error)?) -> Void
    ) {
        do {
            replyHandler(attributes(for: try change(newAttributes, on: item)), nil)
        } catch {
            replyHandler(nil, error)
        }
    }

    // macOS 27 starts again when a folder changes while it is read in parts.
    // Here the program would get an error, so every reading goes on with the
    // listing it began with.
    func enumerateDirectory(
        _ directory: FSItem,
        startingAt cookie: FSDirectoryCookie,
        verifier: FSDirectoryVerifier,
        attributes: FSItem.GetAttributesRequest?,
        packer: FSDirectoryEntryPacker,
        replyHandler: @escaping (FSDirectoryVerifier, (any Error)?) -> Void
    ) {
        do {
            let id: UInt64
            let entries: [WireEntry]
            if cookie == .initial {
                entries = try self.entries(of: directory)
                id = listings.add(entries)
            } else if let found = listings[verifier.rawValue], cookie.rawValue <= UInt64(found.count) {
                (id, entries) = (verifier.rawValue, found)
            } else {
                throw POSIXError(.ESTALE)
            }
            pack(entries, from: Int(cookie.rawValue), attributes: attributes, into: packer)
            replyHandler(FSDirectoryVerifier(rawValue: id), nil)
        } catch {
            replyHandler(verifier, error)
        }
    }

    func readSymbolicLink(_ item: FSItem, replyHandler: @escaping (FSFileName?, (any Error)?) -> Void) {
        replyHandler(nil, POSIXError(.ENOTSUP))
    }

    func getXattr(
        named name: FSFileName,
        of item: FSItem,
        replyHandler: @escaping (Data?, (any Error)?) -> Void
    ) {
        do {
            replyHandler(try xattr(name, of: item), nil)
        } catch {
            replyHandler(nil, error)
        }
    }

    func setXattr(
        named name: FSFileName,
        to value: Data?,
        on item: FSItem,
        policy: FSVolume.SetXattrPolicy,
        replyHandler: @escaping ((any Error)?) -> Void
    ) {
        answer(replyHandler) { try change(name, to: value, of: item, policy: policy) }
    }

    func listXattrs(of item: FSItem, replyHandler: @escaping ([FSFileName]?, (any Error)?) -> Void) {
        do {
            replyHandler(try xattrNames(of: item), nil)
        } catch {
            replyHandler(nil, error)
        }
    }

    func openItem(_ item: FSItem, modes: FSVolume.OpenModes, replyHandler: @escaping ((any Error)?) -> Void) {
        answer(replyHandler) { _ = try openFile(item, writable: modes.contains(.write)) }
    }

    /// `modes` is what stays open. What nobody writes to any more is closed, so
    /// that its bytes are on the disk; a later read opens it again.
    func closeItem(_ item: FSItem, modes: FSVolume.OpenModes, replyHandler: @escaping ((any Error)?) -> Void) {
        let writable = (item as? CodexFoldItem)?.io()?.writable == true
        if modes.isEmpty || (writable && !modes.contains(.write)) {
            closeFile(item)
        }
        replyHandler(nil)
    }

    func read(
        from item: FSItem,
        at offset: off_t,
        length: Int,
        into buffer: FSMutableFileDataBuffer,
        replyHandler: @escaping (Int, (any Error)?) -> Void
    ) {
        do {
            replyHandler(try readFile(item, at: offset, length: length, into: buffer).count, nil)
        } catch {
            replyHandler(0, error)
        }
    }

    func write(
        contents: Data,
        to item: FSItem,
        at offset: off_t,
        replyHandler: @escaping (Int, (any Error)?) -> Void
    ) {
        do {
            replyHandler(try writeFile(item, contents: contents, at: offset).count, nil)
        } catch {
            replyHandler(0, error)
        }
    }

    private func answer(_ reply: ((any Error)?) -> Void, _ work: () throws -> Void) {
        do {
            try work()
            reply(nil)
        } catch {
            reply(error)
        }
    }
}
