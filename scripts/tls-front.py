#!/usr/bin/env python3
"""tls-front.py <https port> <http port> <folder>: put https in front of a test server on loopback.

Uses tls.pem and tls.key in the folder. scripts/test-server.sh --tls makes them and runs this.
"""
import asyncio, ssl, sys

listen, server, work = int(sys.argv[1]), int(sys.argv[2]), sys.argv[3]


async def copy(source, to):
    try:
        while data := await source.read(65536):
            to.write(data)
            await to.drain()
    except OSError:
        pass
    finally:
        to.close()


async def serve(reader, writer):
    try:
        up, down = await asyncio.open_connection("127.0.0.1", server)
    except OSError:
        writer.close()
        return
    await asyncio.gather(copy(reader, down), copy(up, writer))


async def main():
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(work + "/tls.pem", work + "/tls.key")
    async with await asyncio.start_server(serve, "127.0.0.1", listen, ssl=context) as front:
        await front.serve_forever()


asyncio.run(main())
