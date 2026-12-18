// From the repository root run npm ci --prefix codegen && node codegen/generate.mjs
import { readFileSync, writeFileSync } from 'node:fs'
import { createFromRoot } from 'codama'
import { rootNodeFromAnchor } from '@codama/nodes-from-anchor'
import { renderVisitor } from '@codama/renderers-go'

const idl = JSON.parse(readFileSync(new URL('./idl.json', import.meta.url)))
await createFromRoot(rootNodeFromAnchor(idl)).accept(renderVisitor('generated'))

// The Go renderer emits pointers for these nested Anchor options, but the
// Borsh encoder also needs a tag to write the one-byte presence marker.
for (const [file, field] of [
    ['type_config_parameters.go', 'TokenSupply'],
    ['type_pool_fee_parameters.go', 'DynamicFee'],
]) {
    const path = `generated/${file}`
    const source = readFileSync(path, 'utf8')
    const pattern = new RegExp(`^\\s*${field}\\s+\\*\\w+$`, 'm')
    if (!pattern.test(source)) throw new Error(`Review Codama option encoding for ${field}`)
    writeFileSync(path, source.replace(pattern, '$& `bin:"optional"`'))
}
